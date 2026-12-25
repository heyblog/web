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

// Each activation commits independently of both the approval and mail delivery.
// A busy endpoint or transient graph error must not hold up other notification queues.
func processFriendWork(ctx context.Context, q *dbgen.Queries, m *mail.SubmissionMailer, logger *slog.Logger) {
	for range 10 {
		step, cancel := context.WithTimeout(ctx, 3*time.Second)
		more, err := q.ResumeFriendRequest(step)
		cancel()
		if err != nil && logger != nil && ctx.Err() == nil {
			logger.Warn("deferred friend activation failed")
		}
		if err != nil || !more {
			break
		}
	}
	for range 10 {
		if err := deliverFriendNotice(ctx, q, m); err != nil {
			if !errors.Is(err, pgx.ErrNoRows) && logger != nil && ctx.Err() == nil {
				logger.Warn("friend activation notice failed")
			}
			break
		}
	}
}

func deliverFriendNotice(ctx context.Context, q *dbgen.Queries, m *mail.SubmissionMailer) error {
	job, err := q.TakeFriendNotice(ctx)
	if err != nil {
		return err
	}
	if job.Email != nil {
		send, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err = m.SendFriendActivation(send, *job.Email)
		if err != nil && job.Attempts < 4 {
			return err
		}
	}
	return errors.Join(err, q.FinishFriendNotice(ctx, job.RequestID))
}
