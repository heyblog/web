package taskcenter

import (
	"context"
	"strings"
	"time"
)

// The caller holds taskLock. A condition retry reuses the batch, never a sent request.
func (r *Repository) prepareRun(ctx context.Context, id string) error {
	var schedule *string
	var attempt int
	var automatic, rechecking bool
	var retries int
	err := r.db.QueryRow(ctx, `SELECT schedule_id::text,condition_attempt,source IN ('scheduled','event') AND started_at IS NULL,
 condition_retry_at IS NOT NULL,COALESCE((snapshot->>'retries')::int,0) FROM operations.runs WHERE id=$1`, id).Scan(&schedule, &attempt, &automatic, &rechecking, &retries)
	if err != nil {
		return err
	}
	if rechecking {
		// A paused schedule must not resurrect a previously blocked batch on a later heartbeat.
		tag, err := r.db.Exec(ctx, `UPDATE operations.targets t SET state='failed',finished_at=$2
 FROM operations.runs r JOIN operations.schedules s ON r.schedule_id=s.id
 WHERE r.id=$1 AND t.run_id=r.id AND t.state='retry_wait' AND NOT s.enabled`, id, r.now())
		if err != nil || tag.RowsAffected() > 0 {
			return err
		}
		if _, err := r.db.Exec(ctx, `UPDATE operations.runs SET condition_retry_at=NULL,reason='' WHERE id=$1`, id); err != nil {
			return err
		}
		if _, err := r.db.Exec(ctx, `UPDATE operations.targets SET reason='',state='pending' WHERE run_id=$1 AND state='retry_wait' AND reason LIKE 'blocked:%'`, id); err != nil {
			return err
		}
	}
	blocked, err := r.checkTargets(ctx, id, "")
	if err != nil || !automatic || schedule == nil {
		return err
	}
	var runnable, allBlocked bool
	var reason string
	if err := r.db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM operations.targets WHERE run_id=$1 AND state='pending'),
 NOT EXISTS(SELECT FROM operations.targets WHERE run_id=$1 AND reason<>'mock_target' AND (state<>'failed' OR reason NOT LIKE 'blocked:%' OR reason LIKE '%backoff%')),
 reason FROM operations.runs WHERE id=$1`, id).Scan(&runnable, &allBlocked, &reason); err != nil {
		return err
	}
	if runnable {
		_, err = r.db.Exec(ctx, `UPDATE operations.schedules SET blocked_count=0,blocked_at=NULL,blocked_reason='' WHERE id=$1 AND blocked_count>0`, *schedule)
		return err
	}
	if !blocked || !allBlocked || !strings.HasPrefix(reason, "blocked:") {
		return nil
	}
	var count int
	var builtin bool
	err = r.db.QueryRow(ctx, `UPDATE operations.schedules SET blocked_count=blocked_count+1,blocked_reason=$2,blocked_at=$3,
 enabled=blocked_count<2,next_at=CASE WHEN blocked_count<2 THEN next_at END,
 revision=revision+CASE WHEN blocked_count=2 THEN 1 ELSE 0 END
 WHERE id=$1 AND enabled AND blocked_count<3 RETURNING blocked_count,builtin`, *schedule, reason, r.now()).Scan(&count, &builtin)
	if noRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if count == 3 {
		if builtin {
			_, err = r.db.Exec(ctx, `DELETE FROM runtime_cache.address_checks`)
		}
		return err
	}
	if attempt >= retries {
		return nil
	}
	next := r.now().Add(5 * time.Second)
	if _, err = r.db.Exec(ctx, `UPDATE operations.runs SET condition_attempt=condition_attempt+1,condition_retry_at=$2 WHERE id=$1`, id, next); err != nil {
		return err
	}
	_, err = r.db.Exec(ctx, `UPDATE operations.targets SET state='retry_wait',finished_at=NULL,available_at=$2 WHERE run_id=$1 AND reason<>'mock_target'`, id, next)
	return err
}
