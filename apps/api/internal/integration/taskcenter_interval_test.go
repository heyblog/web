//go:build integration

package integration_test

import (
	"net/http"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"

	"github.com/stretchr/testify/require"
	"heyblog.local/taskprotocol"
)

func TestTaskDispatchIntervalPacesTargetsButNotPairedRoutes(t *testing.T) {
	// Given two paths sharing persisted run pacing.
	h := newTaskHarness(t, "monitor")
	insertBlogSite(t.Context(), t, h.fixture.pool, "PacedSite", "Paced site", "paced.example.test")
	configs, err := h.repo.Configurations(t.Context())
	require.NoError(t, err)
	for _, c := range configs {
		if c.Purpose == "monitor" {
			c.Parameters.IntervalMS = 200
			_, err = h.repo.SaveConfiguration(t.Context(), taskAdministrator, c.ID, c.RequestConfigInput)
			require.NoError(t, err)
		}
	}
	insertBlogSite(t.Context(), t, h.fixture.pool, "PacedNext", "Paced next", "next.example.test")
	w := h.start(t)
	first := h.authorization(w, "EO", 0)
	p, err := h.signing.Permit(t.Context(), w.ID, first)
	require.NoError(t, err)
	// When an authorization is retransmitted and another path requests permission.
	repeated, err := h.signing.Permit(t.Context(), w.ID, first)
	require.NoError(t, err)
	require.Equal(t, p.ID, repeated.ID)
	second, err := h.signing.Permit(t.Context(), w.ID, h.authorization(w, "CF", 0))
	require.NoError(t, err)
	// A pair can start together. The following target still observes the interval.
	require.NotEmpty(t, second.ID)
	other, err := h.repo.Claim(t.Context(), h.worker)
	require.NoError(t, err)
	require.NotNil(t, other)
	wait, err := h.signing.Permit(t.Context(), other.ID, h.authorization(other, "CF", 0))
	require.NoError(t, err)
	require.Empty(t, wait.ID)
	require.NotNil(t, wait.RetryAt)
	require.Equal(t, "request_interval", wait.Reason)
	h.now = h.now.Add(200 * time.Millisecond)
	next, err := h.signing.Permit(t.Context(), other.ID, h.authorization(other, "CF", 0))
	require.NoError(t, err)
	require.NotEmpty(t, next.ID)
	var count int
	require.NoError(t, h.fixture.pool.QueryRow(t.Context(), `SELECT count(*) FROM operations.request_attempts WHERE target_id=$1`, w.ID).Scan(&count))
	require.Equal(t, 2, count)
}

func TestMonitorRedirectPacing(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	id := insertBlogSite(ctx, t, h.fixture.pool, "PacedHop1", "Paced", "paced.example.test")
	_, err := h.fixture.pool.Exec(ctx, "UPDATE site_registry.sites SET base_path='/blog' WHERE id=$1", id)
	require.NoError(t, err)
	_, err = h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"interval_ms":12000,"timeout_seconds":60,"transport_allowance_seconds":15,"retries":1}'::jsonb WHERE purpose='monitor'`)
	require.NoError(t, err)
	w := h.start(t)
	start := h.now
	first := h.report(t, w, "CF", 0, 301, nil, http.Header{"Location": {"/blog/"}})
	require.True(t, first.Continue)
	h.report(t, w, "EO", 0, 200, nil, nil)
	h.now = h.now.Add(100 * time.Millisecond)
	a := h.authorization(w, "CF", 0)
	a.RequestKey, a.Hop, a.URL, a.ParentID = "CF:0:1", 1, w.Address+"/", first.Progress.Pending.ParentID
	p, err := h.signing.Permit(ctx, w.ID, a)
	require.NoError(t, err)
	require.NotEmpty(t, p.ID)
	require.NoError(t, h.repo.Sent(ctx, w.ID, taskcenter.Send{Fence: h.fence(w), AttemptID: p.ID}))
	e, err := h.execution.Report(ctx, w.ID, taskprotocol.Report{Fence: h.fence(w), AttemptID: p.ID, Status: 503, PlatformStatus: 200})
	require.NoError(t, err)
	require.False(t, e.Progress.Done)
	require.Equal(t, 1, e.Progress.Attempts)
	wait, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 1))
	require.NoError(t, err)
	require.NotNil(t, wait.RetryAt)
	require.WithinDuration(t, start.Add(12*time.Second), *wait.RetryAt, time.Microsecond)
	h.now = start.Add(12 * time.Second)
	resumed, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, resumed)
	recovered := h.report(t, resumed, "CF", 1, 200, nil, nil)
	require.True(t, recovered.Valid)
	require.Empty(t, recovered.Progress.Path.IgnoredRedirects)
	h.finish(t, resumed)
}

func TestMonitorRedirectHonorsCooldown(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "LimitHop1", "Limited", "limit.example.test")
	w := h.start(t)
	first := h.report(t, w, "CF", 0, 302, nil, http.Header{"Location": {"/next"}})
	a := h.authorization(w, "CF", 0)
	a.RequestKey, a.Hop, a.URL, a.ParentID = "CF:0:1", 1, first.Progress.Pending.URL, first.Progress.Pending.ParentID
	limited := h.report(t, w, "EO", 0, 429, nil, http.Header{"Retry-After": {"30"}})
	wait, err := h.signing.Permit(ctx, w.ID, a)
	require.NoError(t, err)
	require.Empty(t, wait.ID)
	require.NotNil(t, wait.RetryAt)
	require.True(t, limited.Progress.Path.CooldownUntil.Equal(*wait.RetryAt))
	result, err := h.execution.Finish(ctx, w.ID, taskprotocol.Finish{
		Fence: h.fence(w), Reason: "interrupted",
		Failures: []taskprotocol.RouteFailure{{Platform: "CF", Failure: "unknown_delivery"}},
	})
	require.NoError(t, err)
	require.Len(t, result.Paths, 2)
	for _, route := range result.Paths {
		if route.Platform == "CF" {
			require.Equal(t, "UNKNOWN", route.Outcome)
			require.Equal(t, "incomplete_redirect", route.ErrorKind)
			require.Equal(t, 302, route.HTTPStatus)
		}
	}
}
