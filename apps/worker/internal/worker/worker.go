package worker

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"heyblog-worker/internal/config"

	"heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"

	"github.com/google/uuid"
)

type Worker struct {
	config            config.Config
	client            *http.Client
	logger            *slog.Logger
	instance          taskprotocol.Instance
	ready             atomic.Bool
	draining          atomic.Bool
	checkRegistration chan struct{}
}

func New(c config.Config, logger *slog.Logger) *Worker {
	// Edge endpoints and short-lived credentials are supplied by the API per request.
	// Advertise both supported capabilities so the API can route against its managed state.
	platforms := []string{"CF", "EO"}
	return &Worker{config: c, logger: logger, checkRegistration: make(chan struct{}, 1),
		instance: taskprotocol.Instance{Platforms: platforms, InstanceID: uuid.NewString(), Protocol: taskprotocol.ProtocolVersion, Version: c.Version},
		client: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConns: 32, MaxIdleConnsPerHost: 20,
			IdleConnTimeout: time.Minute, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 8 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (w *Worker) edgeClient(c edgerequest.Config) *edgerequest.Client {
	if local := w.config.Local; local != nil {
		c.Resolver = local
		c.HTTPClient = &http.Client{Transport: local.Transport}
		resolve := c.EndpointResolver
		c.EndpointResolver = func(p edgerequest.Provider) (edgerequest.Endpoint, bool) {
			endpoint, ok := resolve(p)
			return endpoint, ok && endpoint.URL == local.Endpoints[string(p)]
		}
	}
	return edgerequest.New(c)
}

func (w *Worker) identity() taskprotocol.WorkerInput {
	return taskprotocol.WorkerInput{Platforms: w.instance.Platforms, InstanceID: w.instance.InstanceID, Protocol: w.instance.Protocol}
}

func (w *Worker) Run(ctx context.Context) {
	poll := time.NewTicker(5 * time.Second)
	defer poll.Stop()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	w.run(ctx, poll.C, heartbeat.C)
}

func (w *Worker) register(ctx context.Context) bool {
	for delay := time.Second; ctx.Err() == nil; delay = min(2*delay, 30*time.Second) {
		info, err := call[taskprotocol.Worker](ctx, w, "register", w.instance)
		if err == nil && info.Online {
			w.draining.Store(info.Draining)
			w.ready.Store(true)
			return true
		}
		if failure, ok := errors.AsType[*APIError](err); ok && failure.Code == taskprotocol.CodeWorkerProtocolMismatch {
			w.logger.Error("worker protocol mismatch", "event", "worker_protocol_mismatch")
			return false
		}
		w.logger.Warn("worker registration unavailable", "event", "worker_registration_failed")
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
		}
	}
	return false
}

func (w *Worker) run(ctx context.Context, poll, heartbeat <-chan time.Time) {
	defer w.ready.Store(false)
	if !w.register(ctx) {
		return
	}
	executions, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() { w.claimLoop(ctx, executions) })
	}
	workers.Go(func() { w.heartbeatLoop(ctx, heartbeat) })
	if len(w.instance.Platforms) > 0 {
		workers.Go(func() {
			ticks := time.NewTicker(5 * time.Second)
			defer ticks.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticks.C:
					if w.ready.Load() && !w.draining.Load() {
						w.pollProbe(ctx)
					}
				}
			}
		})
	}
	for {
		w.schedule(ctx)
		select {
		case <-ctx.Done():
			w.draining.Store(true)
			w.ready.Store(false)
			done := make(chan struct{})
			go func() { workers.Wait(); close(done) }()
			grace := time.NewTimer(25 * time.Second)
			defer grace.Stop()
			select {
			case <-done:
			case <-grace.C:
				stop()
				<-done
			}
			return
		case <-poll:
		}
	}
}

func (w *Worker) heartbeatLoop(ctx context.Context, ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		case <-w.checkRegistration:
			if w.ready.Load() {
				continue
			}
		}
		info, err := call[taskprotocol.Worker](ctx, w, "heartbeat", w.identity())
		if err == nil && info.Online {
			w.draining.Store(info.Draining)
			w.ready.Store(true)
			continue
		}
		w.ready.Store(false)
		if failure, ok := errors.AsType[*APIError](err); ok && failure.Code == taskprotocol.CodeWorkerRegistrationLost {
			w.register(ctx)
		}
	}
}

func (w *Worker) schedule(ctx context.Context) {
	if !w.ready.Load() || w.draining.Load() || ctx.Err() != nil {
		return
	}
	due, err := call[taskprotocol.Due](ctx, w, "due", w.identity())
	if err != nil {
		return
	}
	for _, s := range due.Schedules {
		if !w.ready.Load() || w.draining.Load() || ctx.Err() != nil {
			return
		}
		next, err := s.Configuration.Next(due.ServerTime)
		if err != nil {
			continue
		}
		if _, err := call[struct{}](ctx, w, "dispatch", taskprotocol.Dispatch{
			WorkerInput: w.identity(), ID: s.ID, Revision: s.Revision, At: s.At, NextAt: next}); err != nil {
			w.logger.Warn("schedule dispatch deferred", "event", "task_dispatch_deferred", "schedule_id", s.ID)
		}
	}
}

func (w *Worker) claimLoop(acquisition, executions context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for acquisition.Err() == nil {
		if w.ready.Load() && !w.draining.Load() {
			next, err := call[*taskprotocol.Work](acquisition, w, "claim", w.identity())
			if err == nil && next != nil {
				w.execute(executions, *next)
				continue
			}
		}
		select {
		case <-acquisition.Done():
			return
		case <-ticker.C:
		}
	}
}
