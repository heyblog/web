package deploymentstatus

import (
	"context"
	"time"

	"heyblog-api/internal/platform/config"

	"heyblog.local/taskprotocol"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type WorkerReader interface {
	Workers(context.Context) ([]taskprotocol.Worker, error)
}

func New(pool *pgxpool.Pool, cache *redis.Client, workers WorkerReader, build config.BuildConfig, startedAt time.Time) *Service {
	return newService(Build{Commit: build.Commit, BuiltAt: build.BuiltAt}, startedAt, checks{
		database: func(ctx context.Context) (int64, error) {
			var version int64
			err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(version_id), 0) FROM migration.goose_db_version WHERE is_applied`).Scan(&version)
			return version, err
		},
		redis:   func(ctx context.Context) error { return cache.Ping(ctx).Err() },
		workers: workers.Workers,
	})
}
