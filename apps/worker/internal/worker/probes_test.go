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

func TestProbeDispatchBoundary(t *testing.T) {
	for _, test := range []struct {
		name, url, denial string
		sends             int32
		reason            string
	}{
		{"Edge re-authorizes each hop", "https://8.8.8.8/", "", 1, ""},
		{"block private target before signing", "http://127.0.0.1/", "", 0, "security"},
		{"stop on missing signature", "https://8.8.8.8/", "signature", 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var sent, authorized, reports atomic.Int32
			edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				index := sent.Add(1)
				var wire struct {
					Method     string
					Headers    map[string]string
					StatusOnly bool
				}
				if json.NewDecoder(r.Body).Decode(&wire) != nil || wire.Method != "HEAD" || !wire.StatusOnly || wire.Headers["X-Heyblog-Proof"] != "proof" ||
					r.Header.Get("Authorization") != "Bearer edge" || wire.Headers["Authorization"] != "" || authorized.Load() != index {
					t.Error("invalid dispatch or service credential boundary")
				}
				_, _ = io.WriteString(w, `{"status":204,"attempt":"second","finalUrl":"https://8.8.8.8/next","hops":[{"status":302,"url":"https://8.8.8.8/","location":"/next"},{"status":204,"url":"https://8.8.8.8/next"}],"headers":{"X-Secret":"hidden"},"node":{"colo":"LHR","other":"hidden"},"body":"YWJj"}`)
			}))
			defer edge.Close()
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer worker" {
					t.Error("unexpected API credential")
				}
				var result any
				switch r.URL.Path {
				case "/api/internal/v1/tasks/probes/claim":
					result = taskprotocol.ProbeWork{ID: "probe", Token: "fence", Method: "HEAD", URL: test.url, Platform: "CF", MaxRedirects: 1, TimeoutSeconds: 5, Deadline: time.Now().Add(time.Minute)}
				case "/api/internal/v1/tasks/probes/probe/authorize":
					var in taskprotocol.ProbeAuthorization
					if json.NewDecoder(r.Body).Decode(&in) != nil || in.Token != "fence" || in.Method != "HEAD" {
						t.Error("invalid authorization request")
					}
					if authorized.Add(1) != 1 || in.URL != test.url {
						t.Error("bad redirect")
					}
					result = taskprotocol.Permit{ID: "attempt", EdgeURL: edge.URL, EdgeToken: "edge", Headers: map[string][]byte{"X-HeyBlog-Proof": []byte("proof")}, ExpiresAt: time.Now().Add(time.Minute), Reason: test.denial}
				case "/api/internal/v1/tasks/probes/probe/report":
					reports.Add(1)
					raw, err := io.ReadAll(r.Body)
					var report taskprotocol.ProbeReport
					if err != nil || json.Unmarshal(raw, &report) != nil || report.Reason != test.reason || strings.Contains(string(raw), "hidden") || strings.Contains(string(raw), "YWJj") || strings.Contains(string(raw), "proof") {
						t.Error("unexpected diagnostic data")
					}
					if report.Status == 204 && (report.AttemptID != "second" || report.Colo != "LHR" || report.PlatformStatus != 200) {
						t.Error("missing platform metadata")
					}
				default:
					t.Error("unexpected API path")
				}
				_ = json.NewEncoder(w).Encode(result)
			}))
			defer api.Close()
			w := New(config.Config{APIURL: api.URL, Token: "worker"}, slog.Default())
			defer w.client.CloseIdleConnections()
			w.ready.Store(true)
			w.pollProbe(t.Context())
			expectedAuth, expectedReports := test.sends, test.sends
			if test.denial != "" {
				expectedAuth = 1
			}
			if test.reason != "" {
				expectedReports = 1
			}
			if sent.Load() != test.sends || authorized.Load() != expectedAuth || reports.Load() != expectedReports {
				t.Fatalf("authorized %d, sent %d, reports %d", authorized.Load(), sent.Load(), reports.Load())
			}
		})
	}
}
