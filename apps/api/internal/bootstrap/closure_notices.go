package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"time"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/infrastructure/mail"

	"github.com/jackc/pgx/v5"
)

// A short lease makes delivery independent of the transaction that certified a site.
func startClosureNotices(parent context.Context, queries *dbgen.Queries, mailer *mail.SubmissionMailer, logger *slog.Logger) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				processFriendWork(ctx, queries, mailer, logger)
				for range 10 {
					more, err := deliverClosure(ctx, queries, mailer)
					if err != nil && logger != nil && ctx.Err() == nil {
						logger.Warn("submission closure notification failed")
					}
					if !more || ctx.Err() != nil {
						break
					}
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func deliverClosure(ctx context.Context, q *dbgen.Queries, m *mail.SubmissionMailer) (bool, error) {
	job, err := q.TakeClosureNotice(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if job.SubmitterEmail != nil && job.ReviewerComment != nil {
		sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err = m.SendDecision(sendCtx, mail.SubmissionDecision{Recipient: *job.SubmitterEmail, Action: job.Action, Intent: job.Intent, Status: "CLOSED", Account: job.SourceChannel != "ANONYMOUS", ReviewerComment: *job.ReviewerComment})
		if err != nil && job.Attempts < 4 {
			return true, err
		}
	}
	return true, errors.Join(err, q.FinishClosureNotice(ctx, job.ID))
}
