//go:build integration

package integration_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"heyblog.local/taskprotocol"

	"github.com/stretchr/testify/require"
)

func TestTaskLargeBatch(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	const size = 10000
	c := h.schedule.Configuration
	c.Headers = map[string]string{}
	c.Scope, c.Concurrency, c.RunTimeoutSeconds = "selected", 2, 60
	err := h.fixture.pool.QueryRow(ctx, `WITH blogs AS (
        INSERT INTO site_registry.sites(short_id,normalized_host,blog_status)
        SELECT 'Blog'||lpad(n::text,5,'0'), 'blog-'||n||'.example.test', 'BLOG'
        FROM generate_series(1,$1::integer) n RETURNING id,short_id),profiles AS (INSERT INTO blog.blogs(id,name) SELECT id,short_id FROM blogs)
        SELECT array_agg(id::text) FROM blogs`, size).Scan(&c.SiteIDs)
	require.NoError(t, err)
	require.Len(t, c.SiteIDs, size)
	h.now = time.Now().UTC().Add(time.Second)
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Auth: taskRouteActor{auth.User{ID: h.actor, Role: auth.RoleSysAdmin}}, WebToken: "web-token"})
	body, err := json.Marshal(taskcenter.ManualInput{Kind: "monitor", Configuration: c})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/api/web/management/tasks/runs", bytes.NewReader(body))
	req.Header.Set("Idempotency-Key", "large-batch")
	req.Header.Set(httpapi.WebTokenHeader, "web-token")
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	require.Equal(t, 200, res.Code, res.Body.String())
	var created struct{ ID string }
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &created))
	run := created.ID
	var projected bool
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT jsonb_array_length(r.snapshot->'site_ids')=$2
		AND c.configuration=r.snapshot-'site_ids' FROM operations.runs r
		JOIN runtime_cache.run_configurations c ON c.run_id=r.id WHERE r.id=$1`, run, size).Scan(&projected))
	require.True(t, projected)
	page, err := h.repo.Targets(ctx, run, taskcenter.Query{PageSize: 3})
	require.NoError(t, err)
	require.Equal(t, size, page.Total)
	require.Len(t, page.Items, 3)

	claim := func() *taskprotocol.Work {
		t.Helper()
		w, err := h.repo.Claim(ctx, h.worker)
		require.NoError(t, err)
		require.NotNil(t, w)
		require.Empty(t, w.Configuration.SiteIDs)
		return w
	}
	first, second := claim(), claim()
	require.Equal(t, page.Items[0].ID, first.ID)
	require.Equal(t, page.Items[1].ID, second.ID)
	extra, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, extra)

	// Compare identities, since signatures can differ even for identical claims.
	seen := map[string]bool{}
	authorize := func(w *taskprotocol.Work) {
		t.Helper()
		p, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 0))
		require.NoError(t, err)
		check, err := h.signing.Verify(ctx, string(p.Headers["X-Heyblog-Proof"]))
		require.NoError(t, err)
		require.Equal(t, "valid", check.Status)
		require.Equal(t, w.Address, check.Claims.URL)
		require.Equal(t, p.ID, check.Claims.ID)
		parts := strings.Split(p.EdgeToken, ".")
		require.Equal(t, 3, len(parts))
		body, err := base64.RawURLEncoding.DecodeString(parts[1])
		require.NoError(t, err)
		var claims struct {
			ID      string `json:"jti"`
			Issued  int64  `json:"iat"`
			Expires int64  `json:"exp"`
		}
		require.NoError(t, json.Unmarshal(body, &claims))
		require.Equal(t, h.now.Unix(), claims.Issued)
		require.Equal(t, int64(60), claims.Expires-claims.Issued)
		for _, id := range []string{check.Claims.ID, claims.ID} {
			require.NotEmpty(t, id)
			require.False(t, seen[id])
			seen[id] = true
		}
	}
	authorize(first)
	authorize(second)
	_, err = h.execution.Finish(ctx, first.ID, taskprotocol.Finish{Fence: h.fence(first), Reason: "interrupted"})
	require.NoError(t, err)
	h.report(t, second, "CF", 0, 200, nil, nil)
	h.report(t, second, "EO", 0, 200, nil, nil)
	h.finish(t, second)
	paused, err := h.repo.Control(ctx, taskAdministrator, run, "pause")
	require.NoError(t, err)
	require.Equal(t, taskprotocol.Paused, paused.State)
	require.Equal(t, 1, paused.Counts.Failed)
	require.Equal(t, 1, paused.Counts.Succeeded)
	require.Equal(t, size-2, paused.Counts.Pending)
	_, err = h.repo.Control(ctx, taskAdministrator, run, "resume")
	require.NoError(t, err)
	// Loss of the unlogged projection must preserve execution settings and fencing.
	_, err = h.fixture.admin.Exec(ctx, `DELETE FROM runtime_cache.run_configurations WHERE run_id=$1`, run)
	require.NoError(t, err)
	third := claim()
	require.Equal(t, first.Configuration, third.Configuration)
	require.Equal(t, page.Items[2].ID, third.ID)
	cancelling, err := h.repo.Control(ctx, taskAdministrator, run, "cancel")
	require.NoError(t, err)
	require.Equal(t, taskprotocol.Cancelling, cancelling.State)
	_, err = h.signing.Permit(ctx, third.ID, h.authorization(third, "CF", 0))
	require.Error(t, err)
	_, err = h.execution.Finish(ctx, third.ID, taskprotocol.Finish{Fence: h.fence(third), Reason: "cancelled"})
	require.NoError(t, err)
	retry, err := h.repo.Retry(ctx, taskAdministrator, run, "failed")
	require.NoError(t, err)
	h.now = time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	retried := claim()
	require.Equal(t, retry, retried.RunID)
	require.Equal(t, first.Address, retried.Address)
	authorize(retried)

	// The leased target must stop before the next recovery sweep, even while its lease is valid.
	h.now = h.now.Add(30 * time.Second)
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	h.now = h.now.Add(30 * time.Second)
	_, err = h.signing.Permit(ctx, retried.ID, h.authorization(retried, "EO", 0))
	require.Error(t, err)
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	expired, err := h.repo.Targets(ctx, retry, taskcenter.Query{})
	require.NoError(t, err)
	require.Equal(t, 1, expired.Total)
	require.Equal(t, "timed_out", expired.Items[0].State)
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM runtime_cache.run_configurations WHERE run_id=$1)`, retry).Scan(&projected))
	require.False(t, projected)
}
