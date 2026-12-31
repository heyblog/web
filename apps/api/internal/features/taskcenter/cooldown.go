package taskcenter

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"heyblog.local/taskprotocol"
	"heyblog.local/taskprotocol/retry"
)

func hostDigest(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return addressDigest(strings.TrimSuffix(strings.ToLower(u.Hostname()), "."))
}

func hostDeadline(ctx context.Context, tx pgx.Tx, address string, now time.Time) (*time.Time, error) {
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT retry_at FROM runtime_cache.target_cooldowns WHERE host_digest=$1 AND retry_at>$2`, hostDigest(address), now).Scan(&at)
	if noRows(err) {
		return nil, nil
	}
	return &at, err
}

func limitHost(ctx context.Context, tx pgx.Tx, address string, at time.Time) (*time.Time, error) {
	// PostgreSQL timestamps have microsecond precision. Round up on storage.
	if at.Nanosecond()%1000 != 0 {
		at = at.Truncate(time.Microsecond).Add(time.Microsecond)
	}
	err := tx.QueryRow(ctx, `INSERT INTO runtime_cache.target_cooldowns AS c(host_digest,retry_at) VALUES($1,$2)
 ON CONFLICT(host_digest) DO UPDATE SET retry_at=GREATEST(c.retry_at,excluded.retry_at)
 RETURNING retry_at`, hostDigest(address), at).Scan(&at)
	at = at.UTC()
	return &at, err
}

func (r *Repository) consumed(ctx context.Context, id string, d *taskprotocol.Diagnostics) bool {
	if d != nil && (d.Stage == "dns" || d.Stage == "fetch" || d.Stage == "response" || d.Stage == "redirect_auth") {
		return true
	}
	return r.delivery != nil && r.delivery.Exists(ctx, replayPrefix+"received:"+id).Val() == 1
}

func retryMonitor(in taskprotocol.Report, reason string, used int) bool {
	switch reason {
	case "target_rate_limited", "platform_unavailable", "target_timeout", "target_network", "dns_timeout", "resolver":
		return true
	case "platform_rate_limited":
		return in.PlatformStatus == 429
	case "target_http":
		return retry.HTTPRetry(in.Status, used)
	}
	return false
}

func confirmationDeadline(l Lease) time.Time {
	deadline := l.Deadline
	if started := l.Target.SampleStartedAt; started != nil && started.Add(5*time.Minute).Before(deadline) {
		deadline = started.Add(5 * time.Minute)
	}
	return deadline
}

// A shared cooldown can be extended after a sibling has already reported.
// Close only this path, without reserving an attempt or releasing its sibling.
func deferDispatch(ctx context.Context, tx pgx.Tx, l Lease, in taskprotocol.Authorization, permit *taskprotocol.Permit, until time.Time, reason string) error {
	p := l.Progress[in.Platform]
	if p.Pending != nil || p.Attempts != in.Retry || (p.Attempts > 0 && p.RetryAt == nil) {
		return conflict()
	}
	p.Path.Platform, p.Path.Outcome, p.Path.ErrorKind = in.Platform, "UNKNOWN", reason
	p.Path.CooldownUntil = &until
	if p.RetryAt == nil || until.After(*p.RetryAt) {
		p.RetryAt = &until
	}
	if err := deferConfirmation(ctx, tx, l, &p); err != nil {
		return err
	}
	*permit = taskprotocol.Permit{Reason: "cooldown_deferred", RetryAt: p.RetryAt}
	_, err := tx.Exec(ctx, `UPDATE operations.targets SET progress=jsonb_set(progress,ARRAY[$2],$3) WHERE id=$1`, l.Target.ID, in.Platform, p)
	return err
}

// A delayed confirmation beyond the original run or sample gets a fresh
// round and only the unused portion of the original retry budget.
func deferConfirmation(ctx context.Context, tx pgx.Tx, l Lease, p *taskprotocol.PathProgress) error {
	if l.Target.Kind != "monitor" || p.Done || p.Path.CooldownUntil == nil || p.RetryAt == nil {
		return nil
	}
	if p.RetryAt.Before(confirmationDeadline(l)) {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO runtime_cache.monitor_rechecks(target_id,retry_at,remaining)
 VALUES($1,$2,$3) ON CONFLICT(target_id) DO UPDATE SET retry_at=greatest(monitor_rechecks.retry_at,excluded.retry_at),
 remaining=greatest(monitor_rechecks.remaining,excluded.remaining)`, l.Target.ID, *p.RetryAt, max(0, p.Retries(l.Configuration.Retries)-max(1, p.Attempts)))
	p.Done = true
	return err
}

func (r *Repository) rechecks(ctx context.Context, tx pgx.Tx) error {
	now := r.now()
	if _, err := tx.Exec(ctx, `DELETE FROM runtime_cache.target_cooldowns WHERE retry_at<=$1`, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM runtime_cache.monitor_rechecks q WHERE NOT EXISTS (SELECT FROM operations.targets t WHERE t.id=q.target_id)`); err != nil {
		return err
	}
	var config Configuration
	var site, candidate, address string
	var previous map[string]taskprotocol.PathProgress
	var valid bool
	var remaining int
	var schedule *string
	err := tx.QueryRow(ctx, `WITH due AS (
 DELETE FROM runtime_cache.monitor_rechecks WHERE target_id=(
 SELECT q.target_id FROM runtime_cache.monitor_rechecks q JOIN operations.targets t ON t.id=q.target_id
 JOIN operations.runs run ON run.id=t.run_id
 WHERE q.retry_at<=$1 AND t.finished_at IS NOT NULL AND run.state NOT IN ('paused','pausing')
 AND (run.source='manual' OR NOT EXISTS (SELECT FROM operations.runs active WHERE active.schedule_id=run.schedule_id
 AND active.state IN ('queued','running','pausing','paused','cancelling')))
 ORDER BY q.retry_at LIMIT 1 FOR UPDATE OF q)
 RETURNING *)
 SELECT r.snapshot,coalesce(t.site_id::text,''),coalesce(t.candidate_id::text,''),t.address,d.remaining,
 t.progress-'route', CASE WHEN r.source<>'manual' THEN r.schedule_id::text END,
 COALESCE(
 r.state NOT IN ('cancelled','cancelling') AND t.state NOT IN ('skipped','cancelled') AND NOT r.archived AND r.cleaned_at IS NULL
 AND (r.schedule_id IS NULL OR r.source='manual' OR s.enabled AND NOT s.archived AND s.request_config_id=r.request_config_id)
 AND (r.request_config_id IS NULL OR EXISTS(SELECT FROM operations.request_configs rc
 WHERE rc.id=r.request_config_id AND rc.enabled AND NOT rc.archived AND rc.purpose=r.kind))
 AND ((t.site_id IS NOT NULL AND site.monitoring_generation=t.generation AND site.blog_status='BLOG'
 AND (site.visibility='VISIBLE' OR site.visibility='HIDDEN' AND (r.snapshot->>'include_hidden')::boolean)
 AND NOT directory.is_redirected(site.id)) OR
 (t.candidate_id IS NOT NULL AND a.status='PENDING' AND t.address=`+candidateAddress+`)),false)
 FROM due d JOIN operations.targets t ON t.id=d.target_id JOIN operations.runs r ON r.id=t.run_id
 LEFT JOIN site_registry.sites site ON site.id=t.site_id LEFT JOIN site_review.site_audits a ON a.id=t.candidate_id
 LEFT JOIN operations.schedules s ON s.id=r.schedule_id`, now).Scan(&config, &site, &candidate, &address, &remaining, &previous, &schedule, &valid)
	if noRows(err) {
		return nil
	}
	if err != nil || !valid {
		return err
	}
	// Carry only the retry counter into the new sample. Never mix evidence
	// from the earlier round or send a second request down a healthy route.
	var route []string
	progress := map[string]any{}
	for _, platform := range []string{"EO", "CF"} {
		old := previous[platform]
		if !old.Done || old.RetryAt == nil || old.Path.CooldownUntil == nil {
			continue
		}
		limit := old.Retries(config.Retries) - old.Attempts
		if limit < 0 {
			continue
		}
		// The queue stores remaining retries after a sent request. A route
		// gated before its first dispatch still has its entire budget.
		remaining = max(remaining, limit)
		route = append(route, platform)
		progress[platform] = taskprotocol.PathProgress{PriorAttempts: old.PriorAttempts + old.Attempts, RetryLimit: &limit}
	}
	if len(route) == 0 {
		return nil
	}
	progress["route"] = route
	config.Retries = remaining
	if site != "" {
		config.Scope, config.SiteIDs = "selected", []string{site}
	}
	id, err := r.createRun(ctx, tx, newRun{Schedule: schedule, Kind: "monitor", Configuration: config, At: now, Source: "event", CandidateID: candidate, Address: address})
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE operations.targets SET progress=$2 WHERE run_id=$1`, id, progress)
	}
	return err
}
