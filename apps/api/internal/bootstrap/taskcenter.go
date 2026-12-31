package bootstrap

import (
	"context"
	"log/slog"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/config"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// Signed requests point to the public verification page on the main site.
func taskRepository(pool *pgxpool.Pool, c config.Config) *taskcenter.Repository {
	repo := taskcenter.NewRepository(pool, time.Now).WithRuntime(c.Edge.MasterKey, c.Edge.WorkerToken != "").WithEdgeRuntime(c.Edge.Local, c.Edge.RestoreMaster)
	if c.Mode == config.ModeDevelopment {
		return repo.WithWebBaseURL("http://127.0.0.1:10101")
	}
	return repo
}

func registerTaskCenter(api huma.API, pool *pgxpool.Pool, client *redis.Client, authentication *auth.Service, configuration config.Config, logger *slog.Logger) *taskcenter.Repository {
	repository := taskRepository(pool, configuration).WithDeliveryCache(client)
	signing := taskcenter.NewSigning(repository, configuration.Edge.MasterKey)
	taskcenter.RegisterRoutes(api, taskcenter.Routes{Logger: logger, Redis: client, PublicOrigin: configuration.Edge.PublicOrigin, Probes: taskcenter.NewProbes(repository, signing, client), Repository: repository, Signing: signing, Execution: taskcenter.NewExecution(repository), Auth: authentication, WebToken: configuration.WebToken, WorkerToken: configuration.Edge.WorkerToken})
	return repository
}

func startTaskMaintenance(parent context.Context, pool *pgxpool.Pool, c config.Config, logger *slog.Logger) func() {
	ctx, cancel := context.WithCancel(parent)
	repo := taskRepository(pool, c)
	signing := taskcenter.NewSigning(repo, c.Edge.MasterKey)
	run := func(event string, fn func(context.Context) error) {
		bounded, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		if err := fn(bounded); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "task maintenance failed", "event", event)
		}
	}
	run("signing_maintenance_failed", signing.Maintain)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(5 * time.Second)
		defer timer.Stop()
		rotation := time.NewTicker(time.Minute)
		defer rotation.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-rotation.C:
				run("signing_maintenance_failed", signing.Maintain)
			case <-timer.C:
				run("task_dispatch_failed", repo.Tick)
			}
		}
	}()
	return func() { cancel(); <-done }
}
