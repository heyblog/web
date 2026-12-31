package taskcenter

import (
	"context"
	"net/http"
	"time"

	"heyblog.local/taskprotocol"

	"github.com/jackc/pgx/v5"
)

// During a bulk monitor run coalesce full recovery scans under taskLock.
// Each lease still validates its site and deadline. Authorization independently
// checks readiness. Expirations and new runs always force immediate recovery.
func (r *Repository) sweepForClaim(ctx context.Context, tx pgx.Tx) error {
	now := r.now()
	if elapsed := now.Sub(time.Unix(0, r.lastClaimSweep.Load())); elapsed >= 0 && elapsed < time.Second {
		var bulk bool
		err := tx.QueryRow(ctx, `SELECT (SELECT id FROM operations.targets
       WHERE state IN ('pending','retry_wait') ORDER BY run_id,id LIMIT 1 OFFSET 32) IS NOT NULL
       AND NOT EXISTS(SELECT FROM operations.runs WHERE state IN ('queued','pausing','cancelling')
           OR state='running' AND (kind<>'monitor' OR condition_retry_at IS NOT NULL OR
           EXTRACT(EPOCH FROM ($1-started_at))*1000-paused_ms >= timeout_seconds::bigint*1000))
       AND NOT EXISTS(SELECT FROM operations.targets WHERE state='running' AND lease_until<=$1)`, now).Scan(&bulk)
		if err != nil || bulk {
			return err
		}
	}
	if err := r.sweep(ctx, tx); err != nil {
		return err
	}
	r.lastClaimSweep.Store(now.UnixNano())
	return nil
}

func (r *Repository) Claim(ctx context.Context, in taskprotocol.WorkerInput) (*taskprotocol.Work, error) {
	var work *taskprotocol.Work
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		scoped := r.scoped(tx)
		if err := scoped.worker(ctx, in, true); err != nil {
			return err
		}
		if err := taskLock(ctx, tx); err != nil {
			return err
		}
		if err := r.sweepForClaim(ctx, tx); err != nil {
			return err
		}
		// Evaluate capacity once per run, not once per pending target. The snapshot
		// can include thousands of site IDs and taskLock serializes acquisitions.
		var id string
		var startRun bool
		err := tx.QueryRow(ctx, `WITH available AS MATERIALIZED (
			SELECT r.id FROM operations.runs r
			LEFT JOIN runtime_cache.run_configurations c ON c.run_id=r.id
			WHERE r.state IN ('queued','running') AND r.condition_retry_at IS NULL
			AND (SELECT count(*) FROM operations.targets WHERE worker_id=$2 AND state='running') < 16
			AND (SELECT count(*) FROM operations.targets a WHERE a.run_id=r.id AND a.state='running') <
			    COALESCE((COALESCE(c.configuration,r.snapshot)->>'concurrency')::int,1)
		)
			SELECT t.id::text,r.state='queued' OR r.started_at IS NULL FROM available JOIN operations.runs r ON r.id=available.id
			JOIN LATERAL (SELECT t.id FROM operations.targets t WHERE t.run_id=r.id AND t.state IN ('pending','retry_wait') AND t.available_at<=$1
 AND CASE WHEN t.progress ? 'route' THEN $3::text[] @> ARRAY(SELECT jsonb_array_elements_text(t.progress->'route'))
			WHEN t.route_reason='CN' THEN 'EO'=ANY($3) WHEN t.route_reason='GL' THEN 'CF'=ANY($3)
 WHEN t.kind='monitor' THEN cardinality($3)=2 ELSE EXISTS(SELECT FROM operations.platform_backoff WHERE platform=ANY($3) AND (retry_at IS NULL OR retry_at<=$1)) END
			AND NOT EXISTS(SELECT 1 FROM operations.targets a WHERE a.site_id=t.site_id AND a.kind=t.kind AND a.state='running')
			ORDER BY t.id FOR UPDATE OF t SKIP LOCKED LIMIT 1) t ON true
 ORDER BY r.created_at,t.id FOR UPDATE OF r SKIP LOCKED LIMIT 1`, r.now(), in.InstanceID, in.Platforms).Scan(&id, &startRun)
		if noRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		var token, runID string
		if err := tx.QueryRow(ctx, `UPDATE operations.targets SET state='running',worker_id=$2,lease_token=uuidv7(),lease_until=$3
			WHERE id=$1 RETURNING lease_token::text,run_id::text`, id, in.InstanceID, r.now().Add(120*time.Second)).Scan(&token, &runID); err != nil {
			return err
		}
		if startRun {
			if _, err := tx.Exec(ctx, `UPDATE operations.runs SET state='running',started_at=COALESCE(started_at,$2) WHERE id=$1`, runID, r.now()); err != nil {
				return err
			}
		}
		fence := taskprotocol.Fence{WorkerInput: in, Token: token}
		l, err := scoped.loadLease(ctx, tx, id, fence)
		if err != nil {
			return err
		}
		route, err := scoped.platforms(ctx, tx, l, in.Platforms)
		if err != nil {
			return err
		}
		headers := http.Header{}
		if l.Target.Kind == "rss" && l.Target.FeedID != nil {
			if err := (&Execution{repository: scoped}).feedHeaders(ctx, *l.Target.FeedID, headers); err != nil {
				return err
			}
		}
		w := taskprotocol.Work{ID: id, RunID: runID, Kind: l.Target.Kind, Address: l.Target.Address,
			Token: token, LeaseUntil: *l.Target.LeaseUntil, SampleStartedAt: l.Target.SampleStartedAt,
			Configuration: l.Configuration, Route: route, Progress: l.Progress, Headers: map[string]string{}, MaxBytes: 1 << 20}
		for k := range headers {
			w.Headers[k] = headers.Get(k)
		}
		w.SameOrigin = l.Target.SiteID == ""
		if l.Target.Kind == "verification" {
			w.SameOrigin = true
			var method string
			if err := tx.QueryRow(ctx, `SELECT claim_snapshot->>'method' FROM operations.targets WHERE id=$1`, id).Scan(&method); err != nil {
				return err
			}
			if method == "FILE" {
				w.MaxBytes = 512
			}
		}
		work = &w
		return nil
	})
	return work, err
}

func (r *Repository) loadLease(ctx context.Context, tx pgx.Tx, id string, f taskprotocol.Fence) (Lease, error) {
	var l Lease
	t := &l.Target
	if err := r.worker(ctx, f.WorkerInput, false); err != nil {
		return l, err
	}
	// The run keeps the full selection for history and retry. A lease only needs its own target.
	err := tx.QueryRow(ctx, `SELECT t.id::text,t.run_id::text,COALESCE(t.site_id::text,''),t.feed_id::text,t.claim_id::text,t.kind,
		t.address,t.generation,t.access_scope,t.state,t.lease_token::text,t.lease_until,t.round_id::text,t.sample_started_at,
		t.worker_id::text,t.route_reason,COALESCE(c.configuration,r.snapshot-'site_ids'),r.started_at,r.started_at+r.timeout_seconds*interval '1 second'+r.paused_ms*interval '1 millisecond',t.progress-'route',COALESCE(t.progress->'route','[]')
		FROM operations.targets t JOIN operations.runs r ON r.id=t.run_id
		LEFT JOIN runtime_cache.run_configurations c ON c.run_id=r.id
		WHERE t.id=$1 AND t.worker_id=$2 AND t.lease_token=$3 AND t.state='running' AND t.lease_until>$4
		AND r.state IN ('running','pausing') AND r.cleaned_at IS NULL
		AND EXTRACT(EPOCH FROM ($4-r.started_at))*1000-r.paused_ms < r.timeout_seconds::bigint*1000
		FOR UPDATE OF r,t`,
		id, f.InstanceID, f.Token, r.now()).Scan(&t.ID, &t.RunID, &t.SiteID, &t.FeedID, &t.ClaimID, &t.Kind,
		&t.Address, &t.Generation, &t.AccessScope, &t.State, &t.LeaseToken, &t.LeaseUntil, &t.RoundID, &t.SampleStartedAt,
		&t.WorkerID, &t.RouteReason, &l.Configuration, &l.StartedAt, &l.Deadline, &l.Progress, &l.Route)
	if err != nil {
		return l, taskLookup(err)
	}
	if t.SiteID == "" {
		var valid bool
		err := tx.QueryRow(ctx, `SELECT a.status='PENDING' AND t.address=`+candidateAddress+` FROM operations.targets t JOIN site_review.site_audits a ON a.id=t.candidate_id WHERE t.id=$1 FOR SHARE OF a`, id).Scan(&valid)
		if err != nil {
			return l, err
		}
		if !valid || !l.Configuration.ExcludeSample || !l.Configuration.ForceDual {
			return l, errStaleTarget
		}
		return l, nil
	}
	// Decisions lock the applicant before the site. Follow that order when
	// a worker result and the claim decision share this transaction.
	if t.Kind == "verification" {
		var applicant string
		if err := tx.QueryRow(ctx, `SELECT u.id::text FROM identity.users u
            JOIN site_relations.site_claims c ON c.user_id=u.id
            WHERE c.id=$1 AND u.deleted_at IS NULL AND u.deletion_requested_at IS NULL AND u.access_status='ACTIVE' FOR UPDATE OF u`,
			t.ClaimID).Scan(&applicant); err != nil {
			if noRows(err) {
				return l, errStaleTarget
			}
			return l, err
		}
	}
	var valid bool
	if err := tx.QueryRow(ctx, `SELECT generation=monitoring_generation AND blog_status='BLOG' AND NOT directory.is_redirected(s.id) AND
			(visibility='VISIBLE' OR visibility='HIDDEN' AND (t.kind='verification' OR $2))
			FROM site_registry.sites s JOIN operations.targets t ON t.site_id=s.id WHERE t.id=$1 FOR UPDATE OF s`, id, l.Configuration.IncludeHidden).Scan(&valid); err != nil {
		return l, err
	}
	if !valid {
		return l, errStaleTarget
	}
	if t.Kind == "rss" {
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM blog.site_feeds f JOIN site_registry.sites s ON s.id=f.site_id
			WHERE f.id=$1 AND f.site_id=$2 AND f.is_enabled AND $3=CASE WHEN f.location_type='EXTERNAL'
			THEN f.external_url ELSE s.scheme||'://'||s.normalized_host||f.url_ref END)`,
			t.FeedID, t.SiteID, t.Address).Scan(&valid); err != nil {
			return l, err
		}
		if !valid {
			return l, errStaleTarget
		}
	}
	if t.Kind == "verification" {
		if err := tx.QueryRow(ctx, `SELECT `+currentChallenge+` FROM operations.targets t WHERE t.id=$2`, r.now(), id).Scan(&valid); err != nil {
			return l, err
		}
		if !valid {
			return l, errStaleTarget
		}
	}
	return l, nil
}

func (r *Repository) platforms(ctx context.Context, tx pgx.Tx, l Lease, supported []string) ([]string, error) {
	if len(l.Route) > 0 {
		return l.Route, nil
	}
	route := []string{"EO", "CF"}
	switch l.Target.RouteReason {
	case "CN":
		route = []string{"EO"}
	case "GL":
		route = []string{"CF"}
	default:
		if l.Target.Kind != "monitor" {
			var available []string
			if err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT platform FROM operations.platform_backoff WHERE platform=ANY($1) AND (retry_at IS NULL OR retry_at<=$2))`, supported, r.now()).Scan(&available); err != nil {
				return nil, err
			}
			supported = available
			if len(supported) == 1 {
				route = supported
				break
			}
			var first bool
			if err := tx.QueryRow(ctx, `INSERT INTO operations.route_state(site_id,operation,next_cf) VALUES($1,$2,false)
				ON CONFLICT(site_id,operation) DO UPDATE SET next_cf=NOT operations.route_state.next_cf RETURNING NOT next_cf`,
				l.Target.SiteID, l.Target.Kind).Scan(&first); err != nil {
				return nil, err
			}
			if first {
				route = []string{"CF", "EO"}
			}
		}
	}
	_, err := tx.Exec(ctx, `UPDATE operations.targets SET progress=jsonb_set(progress,'{route}',$2) WHERE id=$1`, l.Target.ID, route)
	return route, err
}
