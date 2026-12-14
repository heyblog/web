package deploymentstatus

import (
	"context"
	"sort"
	"sync"
	"time"

	"heyblog.local/taskprotocol"
)

type State string

const (
	StateHealthy     State = "healthy"
	StateDegraded    State = "degraded"
	StateUnavailable State = "unavailable"
)

type Build struct {
	Commit  string     `json:"commit"`
	BuiltAt *time.Time `json:"built_at,omitempty"`
}

type APIStatus struct {
	Build
	State     State     `json:"state"`
	StartedAt time.Time `json:"started_at"`
}

type DatabaseStatus struct {
	State        State      `json:"state"`
	LastBackupAt *time.Time `json:"last_backup_at,omitempty"`
}

type DependencyStatus struct {
	State State `json:"state"`
}

type WorkerStatus struct {
	State             State      `json:"state"`
	Commit            string     `json:"commit"`
	LatestHeartbeatAt *time.Time `json:"latest_heartbeat_at,omitempty"`
	OnlineCount       int        `json:"online_count"`
	KnownCount        int        `json:"known_count"`
	MixedCommits      bool       `json:"mixed_commits"`
	Draining          bool       `json:"draining"`
}

type DeploymentStatus struct {
	API      APIStatus        `json:"api"`
	Database DatabaseStatus   `json:"database"`
	Redis    DependencyStatus `json:"redis"`
	Worker   WorkerStatus     `json:"worker"`
}

type checks struct {
	database   func(context.Context) error
	lastBackup func(context.Context) (*time.Time, error)
	redis      func(context.Context) error
	workers    func(context.Context) ([]taskprotocol.Worker, error)
}

type Service struct {
	build     Build
	startedAt time.Time
	checks    checks
}

func newService(build Build, startedAt time.Time, probes checks) *Service {
	return &Service{build: build, startedAt: startedAt.UTC(), checks: probes}
}

func (service *Service) Status(ctx context.Context) DeploymentStatus {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	type workerResult struct {
		workers []taskprotocol.Worker
		err     error
	}
	database := make(chan error, 1)
	lastBackup := make(chan *time.Time, 1)
	redis := make(chan error, 1)
	workers := make(chan workerResult, 1)
	var group sync.WaitGroup
	group.Go(func() { database <- service.checks.database(ctx) })
	group.Go(func() {
		verifiedAt, err := service.checks.lastBackup(ctx)
		if err != nil {
			verifiedAt = nil
		}
		lastBackup <- verifiedAt
	})
	group.Go(func() { redis <- service.checks.redis(ctx) })
	group.Go(func() {
		items, err := service.checks.workers(ctx)
		workers <- workerResult{workers: items, err: err}
	})
	group.Wait()

	databaseProbe := <-database
	lastBackupProbe := <-lastBackup
	redisProbe := <-redis
	workerProbe := <-workers
	databaseState := StateHealthy
	if databaseProbe != nil {
		databaseState = StateUnavailable
	}
	redisState := StateHealthy
	if redisProbe != nil {
		redisState = StateUnavailable
	}

	return DeploymentStatus{
		API:      APIStatus{Build: service.build, State: StateHealthy, StartedAt: service.startedAt},
		Database: DatabaseStatus{State: databaseState, LastBackupAt: lastBackupProbe},
		Redis:    DependencyStatus{State: redisState},
		Worker:   summarizeWorkers(workerProbe.workers, workerProbe.err),
	}
}

func summarizeWorkers(workers []taskprotocol.Worker, err error) WorkerStatus {
	if err != nil {
		return WorkerStatus{State: StateUnavailable}
	}
	status := WorkerStatus{State: StateDegraded, KnownCount: len(workers)}
	versions := map[string]struct{}{}
	for _, worker := range workers {
		if status.LatestHeartbeatAt == nil || worker.HeartbeatAt.After(*status.LatestHeartbeatAt) {
			heartbeat := worker.HeartbeatAt.UTC()
			status.LatestHeartbeatAt = &heartbeat
			status.Commit = worker.Version
		}
		if worker.Online {
			status.OnlineCount++
			versions[worker.Version] = struct{}{}
			status.Draining = status.Draining || worker.Draining
		}
	}
	if status.OnlineCount == 0 {
		return status
	}
	status.State = StateHealthy
	status.MixedCommits = len(versions) > 1
	if status.MixedCommits || status.Draining {
		status.State = StateDegraded
	}
	if status.MixedCommits {
		ordered := make([]string, 0, len(versions))
		for version := range versions {
			ordered = append(ordered, version)
		}
		sort.Strings(ordered)
		status.Commit = ordered[0]
	}
	return status
}
