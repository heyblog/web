package edgerequest

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlatformPreflightVsUncertainDelivery(t *testing.T) {
	for _, tc := range []struct {
		status                int
		header, stage, reason string
	}{
		{503, "preflight", "preflight", "platform_unavailable"},
		{503, "", "", "unknown_delivery"},
		{502, "preflight", "", "unknown_delivery"},
		{500, "", "", "unknown_delivery"},
	} {
		c, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-HeyBlog-Execution", tc.header)
			w.WriteHeader(tc.status)
		})
		var observation Observation
		c.config.Record = func(_ context.Context, o Observation) error { observation = o; return nil }
		result, err := c.Execute(t.Context(), probe())
		require.Error(t, err)
		require.Equal(t, tc.reason, observation.Reason)
		require.Equal(t, tc.status, result.PlatformStatus)
		require.Zero(t, result.Status)
		require.Equal(t, tc.stage, result.Diagnostics.Stage)
		require.Equal(t, "response", result.Diagnostics.TransportStage)
		require.Equal(t, observation.Result.Diagnostics, result.Diagnostics)
	}
}

func TestChallengeRetainsStatusAndHopDiagnostics(t *testing.T) {
	for _, status := range []int{200, 302, 503} {
		req := probe()
		req.StatusOnly = true
		c, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(wireResponse{
				Status: status, FinalURL: req.URL,
				Hops:       []wireHop{{URL: req.URL, Status: status, Stage: "response", DNSMS: 15, AuthMS: 10, FetchMS: 30, Challenge: true}},
				Mitigation: &wireMitigation{Provider: "edgeone", Confidence: "suspected"},
			})
		})
		var observation Observation
		c.config.Record = func(_ context.Context, o Observation) error { observation = o; return nil }
		result, err := c.Execute(t.Context(), req)
		require.NoError(t, err)
		require.Equal(t, status, observation.Result.Status)
		require.Equal(t, 200, result.PlatformStatus)
		require.Equal(t, Diagnostics{Stage: "response", Challenge: "edgeone", Confidence: "suspected", DNSMS: 15, AuthMS: 10, FetchMS: 30, TransportStage: "response", TransportMS: result.Diagnostics.TransportMS}, result.Diagnostics)
		require.Equal(t, observation.Result.Diagnostics, result.Diagnostics)
	}
}

func TestInvalidDiagnosticsNeverReachObservers(t *testing.T) {
	req := probe()
	req.StatusOnly = true
	for _, hop := range []wireHop{
		{Stage: "dns", Status: 200},
		{Stage: "response", Status: 200, AuthMS: -1},
		{Stage: "untrusted", Status: 200},
		{Stage: "response", Status: 200, Challenge: true},
	} {
		hop.URL = req.URL
		c, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
			out := wireResponse{Status: 200, FinalURL: req.URL, Hops: []wireHop{hop}}
			if hop.Challenge {
				out.Mitigation = &wireMitigation{Provider: "untrusted", Confidence: "confirmed"}
			}
			_ = json.NewEncoder(w).Encode(out)
		})
		c.config.Record = func(context.Context, Observation) error { t.Error("unsafe observation"); return nil }
		_, err := c.Execute(t.Context(), req)
		require.Error(t, err)
	}
}

func TestPlatformTimeoutAfterTransportWrite(t *testing.T) {
	c, _ := wireClient(t, func(_ http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&wireRequest{})
		<-r.Context().Done()
	})
	var observation Observation
	c.config.Record = func(_ context.Context, o Observation) error { observation = o; return nil }
	req := probe()
	req.Timeout = 150 * time.Millisecond
	result, err := c.Execute(t.Context(), req)
	require.Error(t, err)
	require.Equal(t, "platform_timeout", observation.Reason)
	require.Equal(t, "wrote_request", result.Diagnostics.TransportStage)
	require.Empty(t, result.Diagnostics.Stage)
	require.Zero(t, result.Status)
	require.Positive(t, result.Diagnostics.TransportMS)
}
