package deploymentstatus

import (
	"context"
	"errors"
	"time"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/config"

	"heyblog.local/taskprotocol"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type WorkerReader interface {
	Workers(context.Context) ([]taskprotocol.Worker, error)
}

func New(pool *pgxpool.Pool, cache *redis.Client, workers WorkerReader, build config.BuildConfig, startedAt time.Time) *Service {
	queries := dbgen.New(pool)
	return newService(Build{Commit: build.Commit, BuiltAt: build.BuiltAt}, startedAt, checks{
		database: pool.Ping,
		lastBackup: func(ctx context.Context) (*time.Time, error) {
			verifiedAt, err := queries.GetLastVerifiedDatabaseBackup(ctx)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			if !verifiedAt.Valid {
				return nil, nil
			}
			result := verifiedAt.Time.UTC()
			return &result, nil
		},
		redis:   func(ctx context.Context) error { return cache.Ping(ctx).Err() },
		workers: workers.Workers,
	})
}
