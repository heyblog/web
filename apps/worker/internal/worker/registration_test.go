package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"heyblog-worker/internal/config"

	"heyblog.local/taskprotocol"
)

type apiTransport func(*http.Request) (*http.Response, error)

func (f apiTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer func() { _ = r.Body.Close() }()
	return f(r)
}

func apiResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestWorkerRecoversLostRegistration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := New(config.Config{APIURL: "http://api.test", Version: "test"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		var registered, draining, issued, finished atomic.Bool
		var registrations atomic.Int32
		w.client.Transport = apiTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/internal/v1/tasks/register":
				var instance taskprotocol.Instance
				if err := json.NewDecoder(r.Body).Decode(&instance); err != nil || instance.InstanceID != w.instance.InstanceID {
					t.Errorf("worker changed identity on registration: %v", err)
				}
				if attempt := registrations.Add(1); attempt == 2 || attempt == 3 {
					return apiResponse(503, "{}")
				}
				registered.Store(true)
			case "/api/internal/v1/tasks/heartbeat":
			case "/api/internal/v1/tasks/claim":
				if registered.Load() {
					if draining.Load() {
						t.Error("worker claimed while paused")
					}
					if registrations.Load() > 1 && issued.CompareAndSwap(false, true) {
						return apiResponse(200, `{"id":"fresh","token":"new-lease"}`)
					}
					return apiResponse(200, "null")
				}
			case "/api/internal/v1/tasks/targets/fresh/finish":
				var result taskprotocol.Finish
				if err := json.NewDecoder(r.Body).Decode(&result); err != nil || result.Token != "new-lease" {
					t.Errorf("invalid completion: %v", err)
				}
				finished.Store(true)
				return apiResponse(200, "{}")
			case "/api/internal/v1/tasks/probes/claim":
				return apiResponse(200, "null")
			case "/api/internal/v1/tasks/due":
				return apiResponse(200, "{}")
			default:
				t.Errorf("unexpected worker request %s", r.URL.Path)
			}
			if !registered.Load() {
				return apiResponse(409, `{"code":"worker_registration_lost"}`)
			}
			return apiResponse(200, fmt.Sprintf(`{"online":true,"draining":%t}`, draining.Load()))
		})
		heartbeats := make(chan time.Time, 1)
		go w.run(ctx, nil, heartbeats)
		synctest.Wait()
		if registrations.Load() != 1 || !w.ready.Load() {
			t.Fatal("worker did not start")
		}

		// The next claims race with one another after a restore. Only one loop retries.
		registered.Store(false)
		draining.Store(true)
		for i, delay := range []time.Duration{5 * time.Second, time.Second, 2 * time.Second} {
			time.Sleep(delay)
			synctest.Wait()
			if int(registrations.Load()) != i+2 || w.ready.Load() != registered.Load() {
				t.Fatalf("attempt %d: registrations=%d ready=%v", i, registrations.Load(), w.ready.Load())
			}
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !w.draining.Load() || issued.Load() || !w.ready.Load() {
			t.Fatal("registration did not preserve the manual pause")
		}
		draining.Store(false)
		heartbeats <- time.Now()
		synctest.Wait()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if !finished.Load() || registrations.Load() != 4 {
			t.Fatal("worker failed to finish new work after resume")
		}
	})
}

func TestWorkerDoesNotRegisterOnUnrelatedHeartbeatFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := New(config.Config{APIURL: "http://api.test"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		heartbeat := make(chan time.Time, 1)
		go w.heartbeatLoop(ctx, heartbeat)
		for _, failure := range []struct {
			status int
			body   string
		}{
			{409, `{"code":"worker_protocol_mismatch"}`},
			{409, `{"code":"task_conflict"}`},
			{503, `{"code":"worker_registration_lost"}`},
			{0, ""},
		} {
			w.ready.Store(true)
			w.client.Transport = apiTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api/internal/v1/tasks/heartbeat" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				if failure.status == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return apiResponse(failure.status, failure.body)
			})
			heartbeat <- time.Now()
			synctest.Wait()
			if w.ready.Load() {
				t.Fatalf("worker stayed ready after %d", failure.status)
			}
		}
	})
}
