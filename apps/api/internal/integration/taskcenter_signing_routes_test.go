//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"github.com/stretchr/testify/require"
)

type taskRouteActor struct{ user auth.User }

func (a taskRouteActor) Current(context.Context, *http.Request) (auth.User, error) {
	return a.user, nil
}

func TestSigningMutationsReplayReceiptsWithoutRepeatingChanges(t *testing.T) {
	// Given an authenticated administrator and the real signing persistence boundary.
	h := newTaskHarness(t, "monitor")
	actor := h.actor
	initial, err := h.signing.Events(t.Context())
	require.NoError(t, err)
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Signing: h.signing,
		Auth: taskRouteActor{auth.User{ID: actor, Role: auth.RoleSysAdmin}}, WebToken: "web-token", WorkerToken: "worker-token"})
	request := func(method, path, body, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/web/management/request-signing/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		req.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	// When a generated key response is replayed.
	first := request("POST", "keys", `{}`, "generate")
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	replay := request("POST", "keys", `{}`, "generate")
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	require.JSONEq(t, first.Body.String(), replay.Body.String())
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &created))
	for _, action := range []string{"publish", "activate", "revoke"} {
		for range 2 {
			result := request("POST", "keys/"+created.ID+"/"+action, `{}`, action)
			require.Equal(t, http.StatusOK, result.Code, result.Body.String())
		}
	}
	policy, err := h.signing.Policy(t.Context())
	require.NoError(t, err)
	policy.RotationDays = 30
	body, err := json.Marshal(policy)
	require.NoError(t, err)
	saved := request("PUT", "policy", string(body), "policy")
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	replayed := request("PUT", "policy", string(body), "policy")
	require.Equal(t, http.StatusOK, replayed.Code, replayed.Body.String())
	require.JSONEq(t, saved.Body.String(), replayed.Body.String())
	var returned taskcenter.Policy
	require.NoError(t, json.Unmarshal(saved.Body.Bytes(), &returned))
	// Then every key/transition/policy mutation is durable exactly once, including its audit event.
	require.Equal(t, policy.Revision+1, returned.Revision)
	keys, err := h.signing.Keys(t.Context(), false)
	require.NoError(t, err)
	require.Len(t, keys, 2)
	for _, key := range keys {
		if key.ID == created.ID {
			require.Equal(t, "revoked", key.State)
		}
	}
	events, err := h.signing.Events(t.Context())
	require.NoError(t, err)
	require.Len(t, events, len(initial)+5)
	require.Equal(t, &taskcenter.EventActor{DisplayName: "Signing", Username: "signing_admin"}, events[0].Actor)
	require.Equal(t, 90, events[0].Details.Before.RotationDays)
	require.Equal(t, 30, events[0].Details.After.RotationDays)
	require.Equal(t, http.StatusConflict, request("PUT", "policy", strings.Replace(string(body), "30,", "45,", 1), "policy").Code)
	for _, operation := range []string{"publish", "rotate"} {
		result := request("POST", operation, "{}", operation)
		require.Equal(t, 200, result.Code, result.Body.String())
		repeated := request("POST", operation, "{}", operation)
		require.JSONEq(t, result.Body.String(), repeated.Body.String())
	}
	status := request("GET", "status", "", "")
	require.Equal(t, 200, status.Code)
	require.NotContains(t, status.Body.String(), "private_key")
	var current taskcenter.SigningStatus
	require.NoError(t, json.Unmarshal(status.Body.Bytes(), &current))
	require.Empty(t, current.Reasons)
	require.Len(t, current.Previews, 8)
	require.NotNil(t, current.NextRotationAt)
}

func TestSigningPublicVerificationMatchesHistoricalLogs(t *testing.T) {
	h := newTaskHarness(t, "monitor")
	ctx := t.Context()
	insertBlogSite(ctx, t, h.fixture.pool, "History01", "History", "history.example.test")
	work := h.start(t)
	permit, err := h.signing.Permit(ctx, work.ID, h.authorization(work, "CF", 0))
	require.NoError(t, err)
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Signing: h.signing, Redis: newIntegrationRedis(t), WebToken: "web-token"})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/web/public/request-signing/"+path, strings.NewReader(body))
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, 200, res.Code)
		return res
	}
	verify := func(token, method string) taskcenter.ProofCheck {
		raw, err := json.Marshal(map[string]string{"method": method, "url": work.Address, "token": token})
		require.NoError(t, err)
		res := request("POST", "verify", string(raw))
		var result taskcenter.ProofCheck
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
		return result
	}
	raw := string(permit.Headers["X-Heyblog-Proof"])
	valid := verify("X-HeyBlog-Proof: "+raw, "GET")
	require.Equal(t, "valid", valid.Status)
	require.NotEmpty(t, valid.Claims.Nonce)
	require.Equal(t, "matched", valid.Binding)
	set := request("GET", "jwks", "")
	require.Contains(t, set.Body.String(), valid.KeyID)
	require.NotContains(t, set.Body.String(), "private_key")
	h.now = h.now.Add(6 * time.Minute)
	logLine := "access \"" + string(permit.Headers["User-Agent"]) + "\""
	expired := verify(logLine, "GET")
	require.Equal(t, "expired", expired.Status)
	require.Equal(t, "matched", expired.Binding)
	require.Equal(t, "mismatch", verify(raw, "HEAD").Binding)
	require.NoError(t, h.signing.Transition(ctx, h.actor, valid.KeyID, "revoke"))
	revoked := verify(raw, "GET")
	require.True(t, revoked.Expired)
	require.Equal(t, "revoked", revoked.Status)
	require.Equal(t, "matched", revoked.Binding)
	require.NotContains(t, request("GET", "jwks", "").Body.String(), valid.KeyID)
	require.Equal(t, "invalid", verify(logLine+logLine, "GET").Status)
}
