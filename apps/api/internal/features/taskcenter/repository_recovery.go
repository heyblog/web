package taskcenter

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Both recovery and every lease operation use the same applicant, ownership
// and challenge fence. Only the Worker settling a verified proof may finish it.
const currentChallenge = `EXISTS (
		SELECT FROM site_relations.site_claims c
		JOIN identity.users u ON u.id=c.user_id
		JOIN site_registry.sites site ON site.id=c.site_id AND NOT directory.is_redirected(site.id)
		LEFT JOIN site_relations.site_ownerships owner ON owner.site_id=c.site_id
		WHERE c.id=t.claim_id AND c.site_id=t.site_id AND c.expires_at>$1
		AND u.deleted_at IS NULL AND u.deletion_requested_at IS NULL AND u.access_status='ACTIVE'
		AND (c.status='PENDING' OR c.status='VERIFIED' AND
			(COALESCE((t.progress->'CF'->>'valid')::boolean,false) OR COALESCE((t.progress->'EO'->>'valid')::boolean,false)))
		AND c.token_hash=t.claim_snapshot->>'token_hash' AND c.user_id::text=t.claim_snapshot->>'user_id'
		AND c.address=t.claim_snapshot->>'address' AND c.method=t.claim_snapshot->>'method'
		AND c.email_change_id::text IS NOT DISTINCT FROM t.claim_snapshot->>'email_change_id'
		AND c.email_change_ownership_id::text IS NOT DISTINCT FROM t.claim_snapshot->>'email_change_ownership_id'
		AND (owner.user_id=c.user_id OR owner.id IS NULL AND c.address=site.scheme||'://'||site.normalized_host||site.base_path)
		AND (c.status='VERIFIED' OR c.email_change_id IS NULL OR
			owner.id=c.email_change_ownership_id AND c.address=site.scheme||'://'||site.normalized_host||site.base_path
			AND EXISTS (SELECT FROM identity.email_change_requests e WHERE e.id=c.email_change_id
				AND e.user_id=c.user_id AND e.auth_version=u.auth_version AND e.expires_at>clock_timestamp())))`

func (r *Repository) sweep(ctx context.Context, tx pgx.Tx) error {
	// Callers hold taskLock. A terminal run may still have a request to
	// reconcile, and paused runs can have targets whose identity changed.
	var needed bool
	if err := tx.QueryRow(ctx, `SELECT
		EXISTS(SELECT FROM operations.runs WHERE state IN ('queued','running','pausing','cancelling'))
		OR EXISTS(SELECT FROM operations.targets WHERE state IN ('pending','retry_wait'))
		OR EXISTS(SELECT FROM operations.targets WHERE state='running')
		OR EXISTS(SELECT FROM operations.request_attempts WHERE state IN ('authorized','sent'))`).Scan(&needed); err != nil || !needed {
		return err
	}

	if _, err := tx.Exec(ctx, `UPDATE operations.targets t SET state='skipped',reason='challenge_changed',
		finished_at=$1,lease_token=NULL,lease_until=NULL,worker_id=NULL WHERE kind='verification'
		AND state IN ('pending','running','retry_wait') AND NOT `+currentChallenge, r.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.targets t SET state='skipped',reason='target_changed',finished_at=$1,
 lease_token=NULL,lease_until=NULL,worker_id=NULL WHERE candidate_id IS NOT NULL AND state IN ('pending','running','retry_wait')
 AND NOT EXISTS(SELECT FROM site_review.site_audits a WHERE a.id=t.candidate_id AND a.status='PENDING' AND t.address=`+candidateAddress+`)`, r.now()); err != nil {
		return err
	}
	// Retire stale identities before accounting for outstanding authorizations.
	if _, err := tx.Exec(ctx, `UPDATE operations.targets t SET state='skipped',reason='target_changed',finished_at=$1,
		lease_token=NULL,lease_until=NULL,worker_id=NULL
		FROM site_registry.sites s,operations.runs r LEFT JOIN runtime_cache.run_configurations c ON c.run_id=r.id
		WHERE r.id=t.run_id AND s.id=t.site_id AND t.state IN ('pending','running','retry_wait') AND
		(s.monitoring_generation<>t.generation OR s.blog_status<>'BLOG' OR directory.is_redirected(s.id) OR
		NOT (s.visibility='VISIBLE' OR s.visibility='HIDDEN' AND (t.kind='verification' OR COALESCE((COALESCE(c.configuration,r.snapshot)->>'include_hidden')::boolean,false))) OR
		 t.kind='rss' AND NOT EXISTS(SELECT 1 FROM blog.site_feeds f WHERE f.id=t.feed_id AND f.is_enabled
		   AND f.site_id=t.site_id AND t.address=CASE WHEN f.location_type='EXTERNAL' THEN f.external_url
		    ELSE s.scheme||'://'||s.normalized_host||f.url_ref END))`, r.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.request_statistics s SET unknown=true
		FROM operations.request_attempts a JOIN operations.targets t ON t.id=a.target_id
		WHERE s.attempt_id=a.id AND a.state IN ('authorized','sent')
		AND (t.finished_at IS NOT NULL OR t.state='running' AND t.lease_until<=$1)`, r.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.request_attempts a SET state='unknown'
		FROM operations.targets t WHERE a.target_id=t.id AND a.state IN ('authorized','sent')
		AND (t.finished_at IS NOT NULL OR t.state='running' AND t.lease_until<=$1)`, r.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.targets t SET
		state=CASE WHEN r.state='cancelling' THEN 'cancelled' WHEN recoveries>=3 THEN 'failed' ELSE 'pending' END,
		reason=CASE WHEN r.state='cancelling' THEN 'run_cancelled' WHEN recoveries>=3 THEN 'recovery_limit' ELSE 'lease_expired' END,
		recoveries=LEAST(recoveries+1,4),lease_token=NULL,lease_until=NULL,worker_id=NULL,
		finished_at=CASE WHEN r.state='cancelling' OR recoveries>=3 THEN $1 ELSE NULL END
		FROM operations.runs r WHERE t.run_id=r.id AND t.state='running' AND t.lease_until<=$1`, r.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.runs SET state='timed_out',reason='run_deadline',finished_at=$1
		WHERE state IN ('running','pausing','cancelling') AND started_at IS NOT NULL
		AND EXTRACT(EPOCH FROM ($1-started_at))*1000-paused_ms>=timeout_seconds::bigint*1000`, r.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.request_statistics s SET unknown=true
		FROM operations.request_attempts a JOIN operations.targets t ON t.id=a.target_id JOIN operations.runs r ON r.id=t.run_id
		WHERE s.attempt_id=a.id AND r.state='timed_out' AND a.state IN ('authorized','sent')`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.targets t SET state='timed_out',reason='run_deadline',
		lease_token=NULL,lease_until=NULL,worker_id=NULL,finished_at=$1 FROM operations.runs r
		WHERE t.run_id=r.id AND r.state='timed_out' AND t.state IN ('pending','running','retry_wait')`, r.now()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE operations.request_attempts a SET state='unknown'
		FROM operations.targets t WHERE a.target_id=t.id AND t.state='timed_out'
		AND a.state IN ('authorized','sent')`); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id::text,state IN ('queued','running') AND (condition_retry_at IS NULL OR condition_retry_at<=$1)
 AND EXISTS(SELECT FROM operations.targets WHERE run_id=r.id AND state IN ('pending','retry_wait'))
 FROM operations.runs r WHERE state IN ('queued','running','pausing','cancelling') ORDER BY id`, r.now())
	if err != nil {
		return err
	}
	type active struct {
		ID    string
		Check bool
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[active])
	if err != nil {
		return err
	}
	for _, a := range items {
		if a.Check {
			if err := r.scoped(tx).prepareRun(ctx, a.ID); err != nil {
				return err
			}
		}
		if err := r.aggregate(ctx, tx, a.ID); err != nil {
			return err
		}
	}
	return nil
}
