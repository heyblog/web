package deploymentstatus

import (
	"context"
	"errors"
	"testing"
	"time"

	"heyblog.local/taskprotocol"
)

func TestStatusReportsBuildDependenciesAndWorkerHeartbeat(t *testing.T) {
	t.Parallel()
	startedAt := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	heartbeat := startedAt.Add(time.Minute)
	service := newService(Build{Commit: "api-commit"}, startedAt, checks{
		database: func(context.Context) (int64, error) { return 24, nil },
		redis:    func(context.Context) error { return nil },
		workers: func(context.Context) ([]taskprotocol.Worker, error) {
			return []taskprotocol.Worker{{Version: "worker-commit", HeartbeatAt: heartbeat, Online: true}}, nil
		},
	})

	status := service.Status(t.Context())

	if status.API.State != StateHealthy || status.API.Commit != "api-commit" || !status.API.StartedAt.Equal(startedAt) {
		t.Fatalf("unexpected API status: %#v", status.API)
	}
	if status.Database.State != StateHealthy || status.Database.MigrationVersion != 24 {
		t.Fatalf("unexpected database status: %#v", status.Database)
	}
	if status.Redis.State != StateHealthy {
		t.Fatalf("unexpected Redis status: %#v", status.Redis)
	}
	if status.Worker.State != StateHealthy || status.Worker.Commit != "worker-commit" || status.Worker.OnlineCount != 1 || status.Worker.LatestHeartbeatAt == nil || !status.Worker.LatestHeartbeatAt.Equal(heartbeat) {
		t.Fatalf("unexpected worker status: %#v", status.Worker)
	}
}

func TestStatusDegradesWithoutAConsistentOnlineWorkerAndContainsProbeFailures(t *testing.T) {
	t.Parallel()
	heartbeat := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	service := newService(Build{Commit: "api-commit"}, heartbeat, checks{
		database: func(context.Context) (int64, error) { return 24, errors.New("private database error") },
		redis:    func(context.Context) error { return errors.New("private redis error") },
		workers: func(context.Context) ([]taskprotocol.Worker, error) {
			return []taskprotocol.Worker{
				{Version: "worker-a", HeartbeatAt: heartbeat, Online: true},
				{Version: "worker-b", HeartbeatAt: heartbeat.Add(-time.Second), Online: true},
			}, nil
		},
	})

	status := service.Status(t.Context())

	if status.Database.State != StateUnavailable || status.Database.MigrationVersion != 0 || status.Redis.State != StateUnavailable {
		t.Fatalf("probe failures were not contained: %#v", status)
	}
	if status.Worker.State != StateDegraded || !status.Worker.MixedCommits || status.Worker.OnlineCount != 2 {
		t.Fatalf("mixed worker deployment was not degraded: %#v", status.Worker)
	}
}

func TestStatusContainsWorkerProbeFailure(t *testing.T) {
	t.Parallel()
	service := newService(Build{Commit: "api-commit"}, time.Now(), checks{
		database: func(context.Context) (int64, error) { return 24, nil },
		redis:    func(context.Context) error { return nil },
		workers:  func(context.Context) ([]taskprotocol.Worker, error) { return nil, errors.New("private worker error") },
	})

	if status := service.Status(t.Context()); status.Worker.State != StateUnavailable || status.Worker.Commit != "" {
		t.Fatalf("unexpected worker failure status: %#v", status.Worker)
	}
}
