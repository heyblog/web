package taskcenter

import (
	"context"
	"errors"

	"heyblog-api/internal/features/monitoring"

	"heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"

	"github.com/jackc/pgx/v5"
)

type Execution struct{ repository *Repository }
type ExecutionResult = taskprotocol.ExecutionResult
type PathResult = taskprotocol.PathResult

func NewExecution(r *Repository) *Execution { return &Execution{repository: r} }

func allowFallback(result ExecutionResult) bool {
	if result.BusinessValid {
		return false
	}
	for _, path := range result.Paths {
		switch edgerequest.Kind(path.ErrorKind) {
		case edgerequest.Signature, edgerequest.Security, edgerequest.Cancelled:
			return false
		}
	}
	return true
}

func (e *Execution) Finish(ctx context.Context, id string, in taskprotocol.Finish) (ExecutionResult, error) {
	result := ExecutionResult{Paths: []PathResult{}}
	r := e.repository
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		if err := taskLock(ctx, tx); err != nil {
			return err
		}
		if err := r.scoped(tx).worker(ctx, in.WorkerInput, false); err != nil {
			return err
		}
		var finished bool
		var saved *ExecutionResult
		err := tx.QueryRow(ctx, `SELECT finished_at IS NOT NULL,result FROM operations.targets
			WHERE id=$1 AND worker_id=$2 AND lease_token=$3 FOR UPDATE`, id, in.InstanceID, in.Token).
			Scan(&finished, &saved)
		if err != nil {
			return taskLookup(err)
		}
		if finished {
			if saved != nil {
				result = *saved
			}
			return nil
		}
		if in.Reason == "cancelled" {
			var runID string
			err := tx.QueryRow(ctx, `UPDATE operations.targets t SET state='cancelled',reason='run_cancelled',finished_at=$4,
				lease_until=NULL FROM operations.runs r WHERE t.id=$1 AND t.worker_id=$2 AND t.lease_token=$3
				AND t.state='running' AND r.id=t.run_id AND r.state='cancelling' RETURNING t.run_id::text`,
				id, in.InstanceID, in.Token, r.now()).Scan(&runID)
			if err != nil {
				return taskLookup(err)
			}
			if _, err := tx.Exec(ctx, `UPDATE operations.request_statistics s SET unknown=true
				FROM operations.request_attempts a WHERE s.attempt_id=a.id AND a.target_id=$1
				AND a.state IN ('authorized','sent')`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE operations.request_attempts SET state='unknown'
				WHERE target_id=$1 AND state IN ('authorized','sent')`, id); err != nil {
				return err
			}
			return r.aggregate(ctx, tx, runID)
		}
		l, err := r.scoped(tx).loadLease(ctx, tx, id, in.Fence)
		if err != nil {
			return err
		}
		if len(l.Route) == 0 {
			return conflict()
		}
		expired := l.roundExpired(r.now())
		for _, platform := range l.Route {
			p := l.Progress[platform]
			// An interrupted primary request never started the fallback route.
			if l.Target.Kind != "monitor" && len(result.Paths) > 0 && p.Attempts == 0 && !p.Done && in.Reason == "interrupted" && len(in.Failures) > 0 && in.Failures[0].Platform != platform {
				break
			}
			if !p.Done {
				if r.delivery != nil && p.Attempts > 0 && !p.Path.Consumed {
					var attempt string
					err := tx.QueryRow(ctx, `SELECT id::text FROM operations.request_attempts WHERE target_id=$1 AND platform=$2 AND logical_retry=$3 ORDER BY hop DESC LIMIT 1`, id, platform, p.Attempts-1).Scan(&attempt)
					if err != nil && !noRows(err) {
						return err
					}
					p.Path.Consumed = attempt != "" && r.consumed(ctx, attempt, nil)
				}
				if p.Path.ErrorKind == "interrupted" && p.Attempts > 0 && in.Reason == "" {
					p.Path.ErrorKind = "unknown_delivery"
				} else if expired || in.Reason == "interrupted" || p.Attempts > p.Retries(l.Configuration.Retries) {
					p.Done = true
					p.Path.Platform, p.Path.Outcome, p.Path.ErrorKind = platform, "UNKNOWN", "interrupted"
					for _, failure := range in.Failures {
						if failure.Platform == platform {
							p.Path.ErrorKind = failure.Failure
						}
					}
					// The parent response was received. Issuing the next permit
					// clears Pending atomically, so this hop has not been sent.
					if l.Target.Kind == "monitor" && p.Pending != nil && (p.Path.ErrorKind == "unknown_delivery" || p.Path.ErrorKind == "interrupted") {
						p.Path.ErrorKind = "incomplete_redirect"
					}
					if expired {
						p.Path.ErrorKind = "round_expired"
					}
				} else if l.Target.Kind != "monitor" && !allowFallback(result) {
					break
				} else {
					return conflict()
				}
			}
			result.Paths = append(result.Paths, p.Path)
			result.BusinessValid = result.BusinessValid || p.Valid
			if taskprotocol.BusinessComplete(l.Target.Kind, p) {
				break
			}
		}
		result.Fallback = l.Target.Kind != "monitor" && len(result.Paths) > 1
		state, reason, usable := executionState(l.Target.Kind, result)
		if l.Target.Kind == "monitor" && l.Target.SampleStartedAt != nil && !l.Configuration.ExcludeSample && l.Target.SiteID != "" {
			round := monitoring.Round{SiteID: l.Target.SiteID, Generation: l.Target.Generation, ID: l.Target.RoundID,
				StartedAt: *l.Target.SampleStartedAt, CN: monitoring.Unknown, GL: monitoring.Unknown}
			if len(l.Route) == 1 {
				round.SinglePlatform = l.Route[0]
			}
			for _, p := range result.Paths {
				if p.Platform == "EO" {
					round.CN = monitoring.Outcome(p.Outcome)
				} else {
					round.GL = monitoring.Outcome(p.Outcome)
				}
			}
			if err := monitoring.RecordTx(ctx, tx, round); err != nil && !errors.Is(err, monitoring.ErrStaleGeneration) {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE operations.targets SET state=$2,reason=$3,usable=$4,result=$5,finished_at=$6,lease_until=NULL
			WHERE id=$1`, id, state, reason, usable, result, r.now())
		if err != nil {
			return err
		}
		return r.aggregate(ctx, tx, l.Target.RunID)
	})
	return result, err
}

func executionState(kind string, result ExecutionResult) (string, string, bool) {
	complete, usable := true, result.BusinessValid
	for _, p := range result.Paths {
		if kind == "verification" && p.Outcome == "OK" {
			return "succeeded", p.ErrorKind, true
		}
		if p.Outcome == "UNKNOWN" {
			complete = false
		} else if kind == "monitor" {
			usable = true
		}
	}
	if kind == "monitor" && len(result.Paths) > 0 && complete || kind != "monitor" && result.BusinessValid {
		return "succeeded", "", true
	}
	if usable {
		return "partial_failed", "incomplete_execution", true
	}
	return "failed", "execution_failed", false
}
