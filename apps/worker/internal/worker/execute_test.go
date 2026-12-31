package worker

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"heyblog-worker/internal/config"

	"heyblog.local/taskprotocol"
)

func TestExecuteResumesCompletedProofDecision(t *testing.T) {
	for _, reason := range []string{"proof_mismatch", "security", "signature", "cancelled"} {
		t.Run(reason, func(t *testing.T) {
			outcome := "UNKNOWN"
			if reason == "proof_mismatch" {
				outcome = "OK"
			}
			// Given a received mismatch whose worker stopped before finishing the target.
			finished := 0
			server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/internal/v1/tasks/targets/target/finish" {
					t.Errorf("completed proof decision made another request: %s", r.URL.Path)
					rw.WriteHeader(http.StatusConflict)
					return
				}
				finished++
				var input taskprotocol.Finish
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
				}
				expected := ""
				if reason != "proof_mismatch" {
					expected = "interrupted"
				}
				if input.Reason != expected {
					t.Errorf("completed decision reported as %q", input.Reason)
				}
				if err := json.NewEncoder(rw).Encode(taskprotocol.ExecutionResult{}); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			w := New(config.Config{APIURL: server.URL}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			defer w.client.CloseIdleConnections()
			work := taskprotocol.Work{ID: "target", Kind: "verification", Address: "https://1.1.1.1/",
				MaxBytes: 512, Configuration: taskprotocol.Configuration{TimeoutSeconds: 8},
				Route: []string{"CF", "EO"}, Progress: map[string]taskprotocol.PathProgress{
					"CF": {Done: true, Path: taskprotocol.PathResult{Outcome: outcome, ErrorKind: reason}},
				}}
			// When the lease is recovered.
			w.execute(t.Context(), work)
			// Then the saved business decision finishes without another authorization or send.
			if finished != 1 {
				t.Fatalf("finish calls=%d, want 1", finished)
			}
		})
	}
}

func TestExecuteUsesBusinessCompletionAcrossRoutes(t *testing.T) {
	for _, tc := range []struct {
		kind, outcome, reason string
		valid                 bool
		requests              int
	}{
		{"verification", "OK", "proof_mismatch", false, 1},
		{"verification", "OK", "", true, 1},
		{"rss", "UNKNOWN", "invalid_feed", false, 2},
		{"rss", "OK", "", true, 1},
		{"monitor", "OK", "", true, 2},
		{"verification", "UNKNOWN", "signature", false, 1},
		{"verification", "UNKNOWN", "security", false, 1},
		{"verification", "UNKNOWN", "cancelled", false, 1},
	} {
		t.Run(tc.kind+"/"+tc.reason, func(t *testing.T) {
			// Given two routes and API-owned business evaluations.
			var requests atomic.Int32
			finished := 0
			both := make(chan struct{})
			edge := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
				if requests.Add(1) == 2 {
					close(both)
				}
				if tc.kind == "monitor" {
					select {
					case <-both:
					case <-time.After(3 * time.Second):
						t.Error("monitor did not start both routes concurrently")
					}
				}
				_, _ = io.WriteString(rw, `{"status":200,"headers":{},"body":""}`)
			}))
			defer edge.Close()
			api := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				var result any
				switch {
				case strings.HasSuffix(r.URL.Path, "/authorize"):
					result = taskprotocol.Permit{ID: "attempt", EdgeURL: edge.URL, EdgeToken: "test-service", ExpiresAt: time.Now().Add(time.Minute)}
				case strings.HasSuffix(r.URL.Path, "/sent"):
					result = struct{}{}
				case strings.HasSuffix(r.URL.Path, "/report"):
					result = taskprotocol.Evaluation{Progress: &taskprotocol.PathProgress{Done: true, Valid: tc.valid,
						Path: taskprotocol.PathResult{Outcome: tc.outcome, ErrorKind: tc.reason}}}
				case strings.HasSuffix(r.URL.Path, "/finish"):
					finished++
					result = taskprotocol.ExecutionResult{}
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				if err := json.NewEncoder(rw).Encode(result); err != nil {
					t.Error(err)
				}
			}))
			defer api.Close()
			w := New(config.Config{APIURL: api.URL}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			defer w.client.CloseIdleConnections()
			// When a fresh target executes through the HTTP protocol and Edge transport.
			w.execute(t.Context(), taskprotocol.Work{ID: "target", Kind: tc.kind, Address: "https://1.1.1.1/",
				Route: []string{"CF", "EO"}, MaxBytes: 512, Configuration: taskprotocol.Configuration{TimeoutSeconds: 8}})
			// Then completion, fallback and policy stops preserve their request boundaries.
			if int(requests.Load()) != tc.requests || finished != 1 {
				t.Fatalf("requests=%d finishes=%d, want %d and 1", requests.Load(), finished, tc.requests)
			}
		})
	}
}

func TestRecoveryDoesNotReplayUncertainSendWithRetriesLeft(t *testing.T) {
	finished := false
	api := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/finish") {
			t.Errorf("unexpected replay: %s", r.URL.Path)
			rw.WriteHeader(409)
			return
		}
		finished = true
		_, _ = io.WriteString(rw, "{}")
	}))
	defer api.Close()
	w := New(config.Config{APIURL: api.URL}, slog.Default())
	defer w.client.CloseIdleConnections()
	w.execute(t.Context(), taskprotocol.Work{ID: "target", Kind: "rss", Address: "https://1.1.1.1/", MaxBytes: 512,
		Configuration: taskprotocol.Configuration{TimeoutSeconds: 8, Retries: 2}, Route: []string{"CF"},
		Progress: map[string]taskprotocol.PathProgress{"CF": {Attempts: 1, Path: taskprotocol.PathResult{Outcome: "UNKNOWN", ErrorKind: "interrupted"}}}})
	if !finished {
		t.Fatal("recovered target was not settled")
	}
}

func TestMonitorPreservesBothAuthorizationFailures(t *testing.T) {
	var result taskprotocol.Finish
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/authorize"):
			var a taskprotocol.Authorization
			if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
				t.Error(err)
			}
			if a.Platform == "CF" {
				w.WriteHeader(409)
			} else {
				w.WriteHeader(503)
			}
		case strings.HasSuffix(r.URL.Path, "/finish"):
			if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
				t.Error(err)
			}
			_, _ = io.WriteString(w, "{}")
		default:
			t.Errorf("unexpected send: %s", r.URL.Path)
		}
	}))
	defer api.Close()
	w := New(config.Config{APIURL: api.URL}, slog.Default())
	defer w.client.CloseIdleConnections()
	w.execute(t.Context(), taskprotocol.Work{ID: "target", Kind: "monitor", Address: "https://1.1.1.1/", MaxBytes: 512,
		Configuration: taskprotocol.Configuration{TimeoutSeconds: 8}, Route: []string{"CF", "EO"}})
	if result.Reason != "interrupted" || len(result.Failures) != 2 || result.Failures[0].Failure != "authorization_denied" || result.Failures[1].Failure != "authorization_unavailable" {
		t.Fatal("missing per-route authorization diagnostics")
	}
}

func TestRecoveredRetryWaitsForDeadlineAndHonorsLeaseRelease(t *testing.T) {
	var requests atomic.Int32
	retryAt := time.Now().Add(50 * time.Millisecond)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/authorize") || time.Now().Before(retryAt) {
			t.Errorf("unexpected request before retry or after release: %s", r.URL.Path)
			w.WriteHeader(http.StatusConflict)
			return
		}
		requests.Add(1)
		if err := json.NewEncoder(w).Encode(taskprotocol.Permit{Reason: "request_interval_deferred", RetryAt: new(time.Now().Add(time.Minute))}); err != nil {
			t.Error(err)
		}
	}))
	defer api.Close()
	w := New(config.Config{APIURL: api.URL}, slog.Default())
	defer w.client.CloseIdleConnections()
	w.execute(t.Context(), taskprotocol.Work{ID: "target", Kind: "rss", Address: "https://1.1.1.1/", MaxBytes: 512,
		Configuration: taskprotocol.Configuration{TimeoutSeconds: 8, Retries: 1}, Route: []string{"CF"},
		Progress: map[string]taskprotocol.PathProgress{"CF": {Attempts: 1, RetryAt: &retryAt}}})
	if requests.Load() != 1 {
		t.Fatalf("authorization attempts=%d, want 1", requests.Load())
	}
}

func TestMonitorRetriesOnlyLostReport(t *testing.T) {
	var requests, reports atomic.Int32
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"status":503,"headers":{},"body":""}`)
	}))
	defer edge.Close()
	var first string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var out any = struct{}{}
		switch {
		case strings.HasSuffix(r.URL.Path, "/authorize"):
			out = taskprotocol.Permit{ID: "attempt", EdgeURL: edge.URL, EdgeToken: "test", ExpiresAt: time.Now().Add(time.Minute)}
		case strings.HasSuffix(r.URL.Path, "/report"):
			body, _ := io.ReadAll(r.Body)
			if reports.Add(1) == 1 {
				first = string(body)
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if first != string(body) {
				t.Error("report changed after ambiguous acknowledgement")
			}
			out = taskprotocol.Evaluation{Progress: &taskprotocol.PathProgress{Done: true}}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer api.Close()
	worker := New(config.Config{APIURL: api.URL}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer worker.client.CloseIdleConnections()
	worker.execute(t.Context(), taskprotocol.Work{ID: "target", Kind: "monitor", Address: "https://1.1.1.1/", Route: []string{"CF"}, MaxBytes: 512, Configuration: taskprotocol.Configuration{TimeoutSeconds: 60, TransportAllowanceSeconds: new(15)}})
	if reports.Load() != 2 || requests.Load() != 1 {
		t.Fatalf("reports=%d requests=%d", reports.Load(), requests.Load())
	}
}

func TestDeferredRouteFinishesWithoutDispatch(t *testing.T) {
	var authorized, finished atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/authorize"):
			var in taskprotocol.Authorization
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Platform != "CF" || in.Retry != 0 {
				t.Error("unexpected authorization")
			}
			authorized.Add(1)
			if err := json.NewEncoder(w).Encode(taskprotocol.Permit{Reason: "cooldown_deferred", RetryAt: new(time.Now().Add(time.Hour))}); err != nil {
				t.Error(err)
			}
		case strings.HasSuffix(r.URL.Path, "/finish"):
			var f taskprotocol.Finish
			if err := json.NewDecoder(r.Body).Decode(&f); err != nil || f.Reason != "" || len(f.Failures) != 0 {
				t.Error("deferred route reported as an error")
			}
			finished.Add(1)
			if err := json.NewEncoder(w).Encode(taskprotocol.ExecutionResult{}); err != nil {
				t.Error(err)
			}
		default:
			t.Error("unexpected dispatch", r.URL.Path)
		}
	}))
	defer api.Close()
	w := New(config.Config{APIURL: api.URL}, slog.Default())
	defer w.client.CloseIdleConnections()
	w.execute(t.Context(), taskprotocol.Work{ID: "target", Kind: "monitor", Address: "https://1.1.1.1/", MaxBytes: 512,
		Configuration: taskprotocol.Configuration{TimeoutSeconds: 8, Retries: 3}, Route: []string{"CF", "EO"},
		Progress: map[string]taskprotocol.PathProgress{"EO": {Attempts: 1, RetryLimit: new(0)}}})
	if authorized.Load() != 1 || finished.Load() != 1 {
		t.Fatal("unexpected route replay or lease release")
	}
}
