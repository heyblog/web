package taskcenter

import (
	"context"

	"github.com/jackc/pgx/v5"
	"heyblog.local/taskprotocol"
)

// Keep the configuration snapshot even when a disabled profile blocks dispatch.
func scheduledParameters(ctx context.Context, tx pgx.Tx, id string) (Configuration, error) {
	var c Configuration
	err := tx.QueryRow(ctx, `SELECT parameters FROM operations.request_configs WHERE id=$1 FOR SHARE`, id).Scan(&c)
	return c, err
}

// Tick handles dispatch and recovery when no Worker is online. The same schedule
// revision and occurrence fence is used by Worker-initiated dispatches.
func (r *Repository) Tick(ctx context.Context) error {
	if err := r.transaction(ctx, func(tx pgx.Tx) error {
		if err := taskLock(ctx, tx); err != nil {
			return err
		}
		if err := r.sweep(ctx, tx); err != nil {
			return err
		}
		if err := r.scoped(tx).rechecks(ctx, tx); err != nil {
			return err
		}
		return r.scoped(tx).addressCheck(ctx, tx)
	}); err != nil {
		return err
	}
	rows, err := r.db.Query(ctx, `SELECT id::text,revision,next_at FROM operations.schedules WHERE enabled AND NOT archived AND NOT builtin AND next_at<=$1 ORDER BY next_at,id LIMIT 100`, r.now())
	if err != nil {
		return err
	}
	pending, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (taskprotocol.Dispatch, error) {
		var d taskprotocol.Dispatch
		err := row.Scan(&d.ID, &d.Revision, &d.At)
		return d, err
	})
	if err != nil {
		return err
	}
	for _, d := range pending {
		if _, err := r.dispatch(ctx, d, false); err != nil {
			return err
		}
	}
	return nil
}

const candidateAddress = `((a.proposed_snapshot->>'scheme')||'://'||(a.proposed_snapshot->>'normalized_host')||(a.proposed_snapshot->>'base_path'))`

func (r *Repository) addressCheck(ctx context.Context, tx pgx.Tx) error {
	s, err := scanSchedule(tx.QueryRow(ctx, `SELECT `+scheduleColumns+` FROM operations.schedules s WHERE builtin AND enabled
 AND EXISTS(SELECT FROM runtime_cache.address_checks)
 AND NOT EXISTS(SELECT FROM operations.runs WHERE schedule_id=s.id AND state IN ('queued','running','pausing','paused','cancelling')) FOR UPDATE`))
	if noRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := scheduledParameters(ctx, tx, s.Configuration.RequestConfigID)
	if err != nil {
		return err
	}
	var candidate, valid bool
	var audit, site, address string
	err = tx.QueryRow(ctx, `WITH next AS (SELECT audit_id,candidate FROM runtime_cache.address_checks ORDER BY created_at,audit_id LIMIT 1 FOR UPDATE),
 taken AS (DELETE FROM runtime_cache.address_checks q USING next n WHERE q.audit_id=n.audit_id AND q.candidate=n.candidate RETURNING q.*)
 SELECT a.id::text,q.candidate,COALESCE(a.site_id::text,''),COALESCE(`+candidateAddress+`,''),
 CASE WHEN q.candidate THEN a.status='PENDING' AND (a.action='CREATE' OR s.blog_status='BLOG' AND s.visibility<>'REMOVED' AND NOT directory.is_redirected(s.id))
 ELSE a.status='APPROVED' AND s.monitoring_generation=q.generation AND s.blog_status='BLOG' AND s.visibility<>'REMOVED' AND NOT directory.is_redirected(s.id) END
 FROM taken q JOIN site_review.site_audits a ON a.id=q.audit_id LEFT JOIN site_registry.sites s ON s.id=a.site_id`).Scan(&audit, &candidate, &site, &address, &valid)
	if noRows(err) {
		return nil
	}
	if err != nil || !valid {
		return err
	}
	c := bindParameters(s.Configuration, p)
	c.ForceDual, c.IncludeHidden, c.ExcludeSample = true, true, candidate
	input := newRun{Schedule: &s.ID, Kind: "monitor", Configuration: c, At: r.now(), Source: "event"}
	if candidate {
		if address == "" {
			return nil
		}
		input.CandidateID, input.Address = audit, address
	} else {
		// Serialize the generation check and official target creation with address edits.
		if err := tx.QueryRow(ctx, `SELECT s.id::text FROM site_registry.sites s JOIN site_review.site_audits a ON a.site_id=s.id
 WHERE a.id=$1 AND NOT directory.is_redirected(s.id) AND (s.scheme,s.normalized_host,s.base_path)=(a.final_snapshot->>'scheme',a.final_snapshot->>'normalized_host',a.final_snapshot->>'base_path') FOR SHARE OF s`, audit).Scan(&site); noRows(err) {
			return nil
		} else if err != nil {
			return err
		}
		input.Configuration.Scope = "selected"
		input.Configuration.SiteIDs = []string{site}
	}
	_, err = r.createRun(ctx, tx, input)
	return err
}
