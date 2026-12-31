package worker

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"
)

func (w *Worker) execute(parent context.Context, work taskprotocol.Work) {
	// Per-dispatch deadlines belong to edgerequest. Keep the heartbeat active
	// across retries until the API stops renewing the lease or the run ends.
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	fence := taskprotocol.Fence{WorkerInput: w.identity(), Token: work.Token}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				state, err := call[string](ctx, w, "targets/"+work.ID+"/heartbeat", fence)
				if err != nil || state == "cancelling" {
					cancel()
					if state == "cancelling" {
						ack, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
						defer stop()
						if _, err := call[taskprotocol.ExecutionResult](ack, w, "targets/"+work.ID+"/finish",
							taskprotocol.Finish{Fence: fence, Reason: "cancelled"}); err != nil {
							w.logger.Warn("cancellation acknowledgement unavailable", "event", "task_cancel_ack_failed", "target_id", work.ID)
						}
					}
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-done }()
	finish := taskprotocol.Finish{Fence: fence}
	released := false
	if work.SampleStartedAt != nil && work.Kind == "monitor" && time.Since(*work.SampleStartedAt) > 5*time.Minute {
		finish.Reason = "round_expired"
	} else if work.Kind == "monitor" && len(work.Route) == 2 {
		// Both sessions share the lease and heartbeat, but have separate redirect and retry state.
		var group sync.WaitGroup
		results := make([]routeResult, len(work.Route))
		for i, platform := range work.Route {
			group.Go(func() { results[i] = w.executeRoute(ctx, work, fence, []string{platform}) })
		}
		group.Wait()
		for _, result := range results {
			released = released || result.released
			if result.finish.Reason != "" {
				finish.Reason = result.finish.Reason
				finish.Failures = append(finish.Failures, result.finish.Failures...)
			}
		}
	} else {
		result := w.executeRoute(ctx, work, fence, work.Route)
		finish, released = result.finish, result.released
	}
	if released || ctx.Err() != nil {
		return
	}

	if _, err := call[taskprotocol.ExecutionResult](ctx, w, "targets/"+work.ID+"/finish", finish); err != nil {
		var api *APIError
		if !errors.As(err, &api) || api.Status != http.StatusConflict {
			w.logger.Warn("target completion unavailable", "event", "task_completion_failed", "target_id", work.ID)
		}
	}
}

type routeResult struct {
	finish   taskprotocol.Finish
	released bool
}

func (w *Worker) executeRoute(ctx context.Context, work taskprotocol.Work, fence taskprotocol.Fence, route []string) routeResult {
	reason := ""
	finish := taskprotocol.Finish{Fence: fence}
	released := false
	for _, platform := range route {
		progress := work.Progress[platform]
		// A reserved hop without a receipt may have reached the target.
		// A recovered lease may still execute the other route, never replay this one.
		if progress.Path.ErrorKind == "interrupted" && progress.Attempts > 0 && progress.Pending == nil {
			continue
		}
		if progress.Done {
			if taskprotocol.BusinessComplete(work.Kind, progress) {
				break
			}
			if policyStopped(progress.Path.ErrorKind) {
				reason = "interrupted"
				break
			}
			continue
		}
		session := &requestSession{worker: w, work: work, fence: fence, platform: platform, progress: progress}
		for !session.progress.Done && (session.progress.Pending != nil || session.progress.Attempts <= session.progress.Retries(work.Configuration.Retries)) {
			if session.progress.RetryAt != nil {
				if wait := time.Until(*session.progress.RetryAt); wait > 0 && wait <= 5*time.Second {
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						return routeResult{}
					case <-timer.C:
					}
				}
			}
			session.reported = false
			session.retry = session.progress.Attempts
			session.hop, session.parentID = 0, ""
			address := work.Address
			redirects := work.Configuration.MaxRedirects
			if pending := session.progress.Pending; pending != nil {
				address = pending.URL
				session.retry, session.hop, session.parentID = pending.Retry, pending.Hop, pending.ParentID
				redirects -= pending.Hop
			}
			client := w.edgeClient(edgerequest.Config{TransportAllowance: transportAllowance(work.Configuration.TransportAllowanceSeconds), EndpointResolver: func(p edgerequest.Provider) (edgerequest.Endpoint, bool) {
				if p == edgerequest.Provider(platform) && session.endpoint.URL != "" && session.endpoint.Token != "" {
					return session.endpoint, true
				}
				return edgerequest.Endpoint{}, false
			}, Authorizer: session,
				BeforeDispatch: session.beforeSend, Record: session.record})
			_, err := client.Execute(ctx, edgerequest.Request{URL: address, Method: http.MethodGet,
				Platform:   edgerequest.Provider(platform),
				StatusOnly: work.Kind == "monitor", MaxBytes: work.MaxBytes, Timeout: time.Duration(work.Configuration.TimeoutSeconds) * time.Second,
				MaxRedirects: redirects, SameOrigin: work.SameOrigin})
			if session.deferred {
				break
			}
			if session.released {
				released = true
				break
			}
			if err != nil && (!session.reported || session.progress.Pending != nil || ctx.Err() != nil) {
				cause := taskprotocol.RouteFailure{Platform: platform}
				cause.Failure = "unknown_delivery"
				var failure *edgerequest.Error
				if errors.As(err, &failure) {
					switch failure.Kind {
					case edgerequest.Security, edgerequest.Signature, edgerequest.DNS, edgerequest.Cancelled:
						cause.Failure = string(failure.Kind)
					case edgerequest.Target:
						cause.Failure = "incomplete_redirect"
					case edgerequest.Platform:
						cause.Failure = "platform_unconfigured"
					}
				}
				if session.authorizationFailure != "" {
					cause.Failure = session.authorizationFailure
				}
				finish.Failures = append(finish.Failures, cause)
				reason = "interrupted"
				break
			}
			// Authorization enforces the stored retry deadline and request interval
			// together. Long waits return the target to the scheduler.
			if ctx.Err() != nil {
				break
			}
		}
		if policyStopped(session.progress.Path.ErrorKind) {
			reason = "interrupted"
		}
		if taskprotocol.BusinessComplete(work.Kind, session.progress) {
			break
		}
		if released || ctx.Err() != nil || reason != "" {
			break
		}
	}
	finish.Reason = reason
	return routeResult{finish: finish, released: released}
}

func policyStopped(kind string) bool {
	switch edgerequest.Kind(kind) {
	case edgerequest.Signature, edgerequest.Security, edgerequest.Cancelled, "unknown_delivery", "platform_timeout":
		return true
	default:
		return false
	}
}
