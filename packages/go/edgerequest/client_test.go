package edgerequest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type authorizer struct {
	calls  atomic.Int64
	revoke bool
}

func (a *authorizer) Authorize(_ context.Context, _ Provider, _ string, url string, headers http.Header) (http.Header, error) {
	call := a.calls.Add(1)
	if a.revoke && call > 1 {
		return nil, errors.New("revoked")
	}
	headers.Set("X-HeyBlog-Proof", fmt.Sprintf("fresh-%d-%s", call, url))
	return headers, nil
}
func wireClient(t *testing.T, handler http.HandlerFunc) (*Client, *authorizer) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	authorizer := &authorizer{}
	return New(Config{Endpoints: map[Provider]Endpoint{Cloudflare: {URL: server.URL, Token: "service-secret"}}, Authorizer: authorizer}), authorizer
}
func probe() Request {
	return Request{URL: "https://example.com/start", Method: http.MethodGet, Platform: Cloudflare, Headers: http.Header{"User-Agent": []string{"Custom-UA"}}, MaxBytes: 512, Timeout: time.Second, MaxRedirects: 3, SameOrigin: true}
}
func TestExecuteReceivesAuthorizedChain(t *testing.T) {
	client, auth := wireClient(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer service-secret", r.Header.Get("Authorization"))
		var target map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&target))
		require.NotContains(t, target, "resolvedIP")
		require.Equal(t, true, target["sameOrigin"])
		require.EqualValues(t, 3, target["maxRedirects"])
		require.Equal(t, "Custom-UA", target["headers"].(map[string]any)["User-Agent"])
		require.NotContains(t, target["headers"], "Authorization")
		require.NoError(t, json.NewEncoder(w).Encode(chainResponse("/finish", "https://example.com/finish", 304)))
	})
	var records []Observation
	client.config.Record = func(_ context.Context, o Observation) error { records = append(records, o); return nil }
	result, err := client.Execute(t.Context(), probe())
	require.NoError(t, err)
	require.Equal(t, 304, result.Status)
	require.Equal(t, 2, result.Requests)
	require.EqualValues(t, 1, auth.calls.Load())
	require.Len(t, records, 2)
	require.True(t, records[0].Intermediate)
	require.Equal(t, "/finish", records[0].Result.Headers.Get("Location"))
	require.Equal(t, "next", records[1].Attempt)
	require.Equal(t, "https://example.com/finish", result.FinalURL)
}
func chainResponse(location, final string, status int) wireResponse {
	return wireResponse{Status: status, FinalURL: final, Attempt: "next", Hops: []wireHop{{URL: probe().URL, Status: 302, Location: location}, {URL: final, Status: status}}}
}
func TestMalformedChainNeverReachesRecorder(t *testing.T) {
	for _, w := range []wireResponse{
		chainResponse("/other", "https://example.com/finish", 200),
		chainResponse("/start", probe().URL, 200),
		{Status: 302, Headers: map[string]string{"location": "/other"}},
	} {
		c, a := wireClient(t, func(res http.ResponseWriter, _ *http.Request) { require.NoError(t, json.NewEncoder(res).Encode(w)) })
		c.config.Record = func(_ context.Context, o Observation) error { require.NotEmpty(t, o.Error); return nil }
		_, err := c.Execute(t.Context(), probe())
		require.Error(t, err)
		require.EqualValues(t, 1, a.calls.Load())
	}
}
func TestExecute_when_RedirectTargetsPrivateAddress(t *testing.T) {
	// Given a redirect from a public URL into loopback.
	client, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(chainResponse("http://127.0.0.1/", "http://127.0.0.1/", 200)))
	})
	request := probe()
	request.SameOrigin = false
	// When Go validates the next hop.
	result, err := client.Execute(t.Context(), request)
	// Then no second edge request is dispatched.
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Security, failure.Kind)
	require.Equal(t, 1, result.Requests)
}
func TestExecute_when_ProofRedirectChangesOrigin(t *testing.T) {
	// Given a proof response redirecting to another public origin.
	client, auth := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(chainResponse("https://other.example.com/", "https://other.example.com/", 200)))
	})
	// When following an origin-bound proof request.
	result, err := client.Execute(t.Context(), probe())
	// Then the other origin is rejected before authorization or dispatch.
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Security, failure.Kind)
	require.Equal(t, 1, result.Requests)
	require.EqualValues(t, 1, auth.calls.Load())
}
func TestExecute_when_BudgetIsExhausted(t *testing.T) {
	// Given a denied per-platform reservation.
	client, _ := wireClient(t, func(http.ResponseWriter, *http.Request) { t.Error("budget rejection dispatched a request") })
	client.config.BeforeDispatch = func(context.Context, Provider) error { return errors.New("exhausted") }
	// When a manual or scheduled request is attempted.
	result, err := client.Execute(t.Context(), probe())
	// Then the platform remains untouched and the error is not target health.
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Backoff, failure.Kind)
	require.Zero(t, result.Requests)
}
func TestExecute_when_EdgeEnvelopeExceedsLimit(t *testing.T) {
	// Given an authenticated but malformed edge response.
	client, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(wireResponse{Status: 200, Body: make([]byte, 513)}))
	})
	// When the response crosses the wire boundary.
	_, err := client.Execute(t.Context(), probe())
	// Then oversized content is classified as a platform protocol failure.
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Platform, failure.Kind)
}

func TestPlatformRejectionIsNotATargetStatus(t *testing.T) {
	for _, code := range []int{401, 429, 503, 200} {
		client, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			if code == 200 {
				_ = json.NewEncoder(w).Encode(wireResponse{Status: 429})
			}
		})
		var observed Observation
		client.config.Record = func(_ context.Context, o Observation) error { observed = o; return nil }
		result, err := client.Execute(t.Context(), probe())
		require.Equal(t, code, result.PlatformStatus)
		if code == 200 {
			require.NoError(t, err)
			require.Equal(t, 429, observed.Result.Status)
			require.Empty(t, observed.Reason)
		} else {
			require.Error(t, err)
			require.Zero(t, observed.Result.Status)
			require.Equal(t, map[int]string{401: "platform_auth", 429: "platform_rate_limited", 503: "unknown_delivery"}[code], observed.Reason)
		}
	}
}

func TestRedirectLimitPreservesLastResponse(t *testing.T) {
	c, _ := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(wireResponse{
			FinalURL: probe().URL, Error: "incomplete_redirect",
			Hops: []wireHop{{URL: probe().URL, Status: 301, Location: "/next", Error: "incomplete_redirect"}},
		}))
	})
	var obs Observation
	c.config.Record = func(_ context.Context, o Observation) error { obs = o; return nil }
	request := probe()
	request.MaxRedirects = 0
	_, err := c.Execute(t.Context(), request)
	require.Error(t, err)
	require.Equal(t, Target, obs.Error)
	require.Equal(t, "incomplete_redirect", obs.Reason)
	require.Equal(t, 301, obs.Result.Status)
	require.Equal(t, "/next", obs.Result.Headers.Get("Location"))
}

func TestSiteRedirectLimit(t *testing.T) {
	req := probe()
	req.MaxRedirects = 10
	current := req.URL
	var hops []wireHop
	for i := range 10 {
		next := fmt.Sprintf("https://example.com/%d", i)
		hops = append(hops, wireHop{URL: current, Status: 303, Location: next})
		current = next
	}
	hops = append(hops, wireHop{URL: current, Status: 200})
	client, auth := wireClient(t, func(w http.ResponseWriter, _ *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(wireResponse{Status: 200, FinalURL: current, Hops: hops}))
	})
	result, err := client.Execute(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, result.Redirects, 10)
	req.MaxRedirects = 11
	_, err = client.Execute(t.Context(), req)
	require.Error(t, err)
	require.EqualValues(t, 1, auth.calls.Load())
}
