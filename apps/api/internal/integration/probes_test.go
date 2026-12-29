//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/httpapi"

	"heyblog.local/taskprotocol"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type probeActor struct{ user auth.User }

func (a *probeActor) Current(context.Context, *http.Request) (auth.User, error) { return a.user, nil }

func TestEdgeProbeRoutes(t *testing.T) {
	ctx := t.Context()
	f := newCredentialFixture(t)
	actor := &probeActor{auth.User{ID: f.actor, Role: auth.RoleAdmin, Permissions: []auth.Permission{auth.PermissionTaskManage}}}
	now := time.Now().UTC()
	repo := taskcenter.NewRepository(f.pool, func() time.Time { return now }).WithRuntime(make([]byte, 32), true)
	pairTaskEdges(t, repo, f.pool, f.actor)
	signing := taskcenter.NewSigning(repo, make([]byte, 32))
	taskcenter.RegisterRoutes(f.router.API, taskcenter.Routes{Repository: repo, Signing: signing, Redis: f.redis, Probes: taskcenter.NewProbes(repo, signing, f.redis), Auth: actor, WebToken: credentialWebToken, WorkerToken: "probe-worker"})
	const web = "/api/web/management/tasks/probes"
	const internal = "/api/internal/v1/tasks/probes/"
	request := func(path, key string, body any, status int) string {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		method := http.MethodPost
		if body == nil {
			method = http.MethodGet
			raw = nil
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if key == "worker" {
			req.Header.Set("Authorization", "Bearer probe-worker")
		} else {
			req.Header.Set(httpapi.WebTokenHeader, credentialWebToken)
			req.Header.Set("Idempotency-Key", key)
		}
		res := httptest.NewRecorder()
		f.router.ServeHTTP(res, req)
		require.Equal(t, status, res.Code, res.Body.String())
		if path == "/api/edge/consume" {
			return res.Header().Get("X-HeyBlog-Continuation")
		}
		return res.Body.String()
	}
	var configID string
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT id::text FROM operations.request_configs WHERE purpose='monitor'").Scan(&configID))
	input := map[string]string{"platform": "both", "method": "HEAD", "request_config_id": configID, "url": "https://probe.example.test/?private=value"}
	request(web, "custom", input, 403)
	actor.user.Role = auth.RoleSysAdmin
	input["url"] = "http://127.0.0.1/"
	request(web, "private", input, 422)
	input["url"] = "https://probe.example.test/?private=value"
	request(web, "worker", input, 401)
	queued := request(web, "missing", input, 202)
	var receipt struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal([]byte(queued), &receipt))
	require.Contains(t, request(web+"/"+receipt.ID, "", nil, 200), "no_worker")

	// Allow registered hidden blogs but keep arbitrary addresses  restricted.
	actor.user.Role = auth.RoleAdmin
	delete(input, "url")
	input["short_id"] = "Pr0be0001"
	site := insertBlogSite(ctx, t, f.pool, input["short_id"], "Diagnostic target", "probe.example.test")
	_, err := f.pool.Exec(ctx, "UPDATE site_registry.sites SET visibility='HIDDEN',visibility_reason='test' WHERE id=$1", site)
	require.NoError(t, err)
	worker := taskprotocol.WorkerInput{InstanceID: uuid.NewString(), Protocol: taskprotocol.ProtocolVersion, Platforms: []string{"CF"}}
	_, err = repo.Register(ctx, taskprotocol.Instance{InstanceID: worker.InstanceID, Protocol: worker.Protocol, Platforms: worker.Platforms, Version: "probe"})
	require.NoError(t, err)
	key, err := signing.Generate(ctx, f.actor)
	require.NoError(t, err)
	for _, action := range []string{"publish", "activate"} {
		require.NoError(t, signing.Transition(ctx, f.actor, key, action))
	}
	created := request(web, "dual", input, 202)
	require.JSONEq(t, created, request(web, "dual", input, 202))
	require.NoError(t, json.Unmarshal([]byte(created), &receipt))
	input["method"] = "GET"
	request(web, "dual", input, 409)
	actor.user.ID = uuid.NewString()
	request(web+"/"+receipt.ID, "", nil, 404)
	actor.user.ID = f.actor
	request(internal+"claim", "", worker, 401)
	var work taskprotocol.ProbeWork
	require.NoError(t, json.Unmarshal([]byte(request(internal+"claim", "worker", worker, 200)), &work))
	require.Equal(t, receipt.ID, work.ID)
	require.True(t, work.SameOrigin)
	require.Equal(t, "HEAD", work.Method)
	require.Equal(t, "https://probe.example.test/", work.URL)
	authorize := internal + work.ID + "/authorize"
	authz := taskprotocol.ProbeAuthorization{Fence: taskprotocol.Fence{WorkerInput: worker, Token: work.Token}, Platform: "CF", Method: work.Method, URL: "https://other.example.test/"}
	request(authorize, "worker", authz, 409)
	authz.URL = work.URL
	var permit taskprotocol.Permit
	require.NoError(t, json.Unmarshal([]byte(request(authorize, "worker", authz, 200)), &permit))
	require.NotEmpty(t, permit.Headers[http.CanonicalHeaderKey("X-HeyBlog-Proof")])
	request(authorize, "worker", authz, 409)
	continuation := request("/api/edge/consume", "", map[string]string{"token": permit.EdgeToken}, 204)
	next := map[string]any{"continuation": continuation, "url": work.URL, "status": 302, "location": "/sensitive?private=value", "durationMs": 1}
	var second struct {
		Attempt string
		URL     string
		Token   string
	}
	require.NoError(t, json.Unmarshal([]byte(request("/api/edge/advance", "", next, 200)), &second))
	require.NotEmpty(t, second.Attempt)
	require.NotEqual(t, permit.ID, second.Attempt)
	require.Equal(t, work.URL+"sensitive?private=value", second.URL)
	request("/api/edge/consume", "", map[string]string{"token": second.Token}, 204)
	report := taskprotocol.ProbeReport{Fence: authz.Fence, Platform: "CF", AttemptID: second.Attempt, Status: 204, PlatformStatus: 200}
	request(internal+work.ID+"/report", "worker", report, 200)
	result := request(web+"/"+receipt.ID, "", nil, 200)
	for _, secret := range []string{"private", "sensitive", work.Token, string(permit.Headers[http.CanonicalHeaderKey("X-HeyBlog-Proof")])} {
		require.NotContains(t, result, secret)
	}
	for _, expected := range []string{"partial_failed", "missing_eo", `"http_status":204`, `"requests":2`} {
		require.Contains(t, result, expected)
	}
	var rows int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations.request_statistics)+(SELECT count(*) FROM operations.runs)+(SELECT count(*) FROM operations.request_attempts)`).Scan(&rows))
	require.Zero(t, rows)
	_, err = f.pool.Exec(ctx, "UPDATE site_registry.sites SET visibility='REMOVED' WHERE id=$1", site)
	require.NoError(t, err)
	request(web, "removed", input, 422)
	// A signed custom route is no longer usable when the configuration changes after claiming.
	actor.user.Role = auth.RoleSysAdmin
	delete(input, "short_id")
	input["url"] = "https://probe.example.test/?private=value"
	input["platform"] = "CF"
	request(web, "changed", input, 202)
	require.NoError(t, json.Unmarshal([]byte(request(internal+"claim", "worker", worker, 200)), &work))
	_, err = f.pool.Exec(ctx, `UPDATE operations.request_configs SET revision=revision+1 WHERE id=$1`, configID)
	require.NoError(t, err)
	authz.URL, authz.Method, authz.Token = work.URL, work.Method, work.Token
	denied := request(internal+work.ID+"/authorize", "worker", authz, 200)
	require.Contains(t, denied, "configuration_changed")
	require.NotContains(t, denied, "Proof")
	// Replaying the same receipt consumes no quota and an unclaimed probe expires.
	for range 7 {
		require.NoError(t, json.Unmarshal([]byte(request(web, uuid.NewString(), input, 202)), &receipt))
	}
	request(web, "throttled", input, 429)
	now = now.Add(3 * time.Minute)
	require.Contains(t, request(web+"/"+receipt.ID, "", nil, 200), "probe_timeout")
}
