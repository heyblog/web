//go:build integration

package integration_test

import (
	"net/http"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/httpapi"

	"github.com/stretchr/testify/require"
	"heyblog.local/taskprotocol"
)

func TestRetryDeadlineSurvivesPairedLeaseRelease(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "WaitTest1", "Wait", "retry.example.test")
	request := taskLaunchClient(t, h)
	c := h.schedule.Configuration
	c.TimeoutSeconds, c.IntervalMS, c.Retries = 8, 0, 2
	c.Headers, c.SiteIDs = map[string]string{}, []string{}
	c.RetryOptions = taskprotocol.RetryOptions{RetryStrategy: "fixed", RetryBaseDelayMS: new(7000), RetryMaxDelayMS: new(6000), JitterRatio: new(0), BackoffFactor: new(2)}
	input := taskcenter.RequestConfigInput{Name: "Retry policy", Purpose: "monitor", Enabled: true, Parameters: c}
	request("request-configs", "invalid-policy", input, 422, &httpapi.Problem{})
	input.Parameters.RetryMaxDelayMS = new(8000)
	var saved taskcenter.RequestConfig
	request("request-configs", "fixed-policy", input, 200, &saved)
	require.Equal(t, input.Parameters.RetryOptions, saved.Parameters.RetryOptions)
	h.schedule.Configuration.RequestConfigID = saved.ID
	schedule, err := h.repo.Save(ctx, taskAdministrator, h.schedule.ID, h.schedule.ScheduleInput)
	require.NoError(t, err)
	require.Equal(t, input.Parameters.RetryOptions, schedule.Configuration.RetryOptions)
	w := h.start(t)
	require.Equal(t, input.Parameters.RetryOptions, w.Configuration.RetryOptions)

	// Both routes share a lease. A long delay on one must let the other finish.
	eo, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "EO", 0))
	require.NoError(t, err)
	require.NoError(t, h.repo.Sent(ctx, w.ID, taskcenter.Send{Fence: h.fence(w), AttemptID: eo.ID}))
	first := h.report(t, w, "CF", 0, 429, nil, http.Header{"Retry-After": {"12"}})
	require.False(t, first.Progress.RetryAt.Before(h.now.Add(14*time.Second)))
	require.WithinDuration(t, h.now.Add(14*time.Second), *first.Progress.RetryAt, time.Microsecond)
	wait, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 1))
	require.NoError(t, err)
	require.Empty(t, wait.ID)
	require.Equal(t, "request_interval", wait.Reason)
	_, err = h.execution.Report(ctx, w.ID, taskprotocol.Report{Fence: h.fence(w), AttemptID: eo.ID, Status: 200})
	require.NoError(t, err)
	wait, err = h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 1))
	require.NoError(t, err)
	require.Equal(t, "request_interval_deferred", wait.Reason)
	require.Equal(t, *first.Progress.RetryAt, *wait.RetryAt)
	before, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, before)

	// After a new lease only the failed route retries. The fixed delay
	// remains seven seconds even on the second retry.
	h.now = *first.Progress.RetryAt
	resumed, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, resumed)
	require.True(t, resumed.Progress["EO"].Done)
	require.Equal(t, first.Progress.RetryAt, resumed.Progress["CF"].RetryAt)
	second := h.report(t, resumed, "CF", 1, 503, nil, nil)
	require.Equal(t, h.now.Add(7*time.Second), *second.Progress.RetryAt)
	h.now = *second.Progress.RetryAt
	final := h.report(t, resumed, "CF", 2, 200, nil, nil)
	require.True(t, final.Progress.Done)
	require.Nil(t, final.Progress.RetryAt)
	h.finish(t, resumed)
	history, err := h.repo.Attempts(ctx, w.RunID, taskcenter.Query{Platform: "CF"})
	require.NoError(t, err)
	require.Len(t, history.Items, 3)
	require.Nil(t, history.Items[0].RetryWaitMS)
	require.EqualValues(t, 14000, *history.Items[1].RetryWaitMS)
	require.EqualValues(t, 7000, *history.Items[2].RetryWaitMS)
}

func TestRSSUsesZeroDelayButSkipsInvalidContentRetries(t *testing.T) {
	h, w, _ := newFeedTask(t)
	h.report(t, w, w.Route[0], 0, 200, validTaskFeed, nil)
	h.finish(t, w)

	_, err := h.fixture.pool.Exec(t.Context(), `UPDATE operations.request_configs SET parameters=parameters||'{"retries":2,"retry_base_delay_ms":0,"interval_ms":0}'::jsonb WHERE purpose='rss'`)
	require.NoError(t, err)
	w = h.start(t)
	first := h.report(t, w, w.Route[0], 0, 503, nil, nil)
	require.Equal(t, h.now, *first.Progress.RetryAt)
	second := h.report(t, w, w.Route[0], 1, 200, []byte("invalid feed"), nil)
	require.Equal(t, "invalid_feed", second.Reason)
	require.True(t, second.Progress.Done)
	require.Nil(t, second.Progress.RetryAt)
}

func TestMonitorConfirmedChallengeAndRetryBudget(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "TestGate1", "Challenge", "challenge.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"retries":5,"retry_base_delay_ms":0,"interval_ms":0,"timeout_seconds":60,"transport_allowance_seconds":15}'::jsonb WHERE purpose='monitor'`)
	require.NoError(t, err)
	w := h.start(t)
	require.Equal(t, 15, *w.Configuration.TransportAllowanceSeconds)
	permit, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 0))
	require.NoError(t, err)
	require.NoError(t, h.repo.Sent(ctx, w.ID, taskcenter.Send{Fence: h.fence(w), AttemptID: permit.ID}))
	got, err := h.execution.Report(ctx, w.ID, taskprotocol.Report{Fence: h.fence(w), AttemptID: permit.ID, Status: 200, PlatformStatus: 200, Diagnostics: &taskprotocol.Diagnostics{Stage: "response", Challenge: "cloudflare", Confidence: "confirmed"}})
	require.NoError(t, err)
	require.Equal(t, "challenge", got.Reason)
	require.True(t, got.Progress.Done)
	require.True(t, got.Progress.Path.Consumed)
	require.Equal(t, "UNKNOWN", got.Progress.Path.Outcome)
	for i := 0; i <= 5; i++ {
		result := h.report(t, w, "EO", i, 503, nil, nil)
		require.Equal(t, i == 5, result.Progress.Done)
	}
	h.finish(t, w)
}
func TestMonitorDeferredLimit(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "TestWait1", "Wait", "limit.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"retries":1,"interval_ms":0}'::jsonb WHERE purpose='monitor'`)
	require.NoError(t, err)
	w := h.start(t)
	h.report(t, w, "EO", 0, 200, nil, nil)
	limited := h.report(t, w, "CF", 0, 503, nil, http.Header{"Retry-After": {"360"}})
	require.Equal(t, "target_rate_limited", limited.Reason)
	require.True(t, limited.Progress.Done)
	h.finish(t, w)
	h.now = h.now.Add(391 * time.Second)
	_, err = h.repo.Register(ctx, taskprotocol.Instance{Platforms: h.worker.Platforms, InstanceID: h.worker.InstanceID, Protocol: h.worker.Protocol, Version: "integration"})
	require.NoError(t, err)
	require.NoError(t, h.repo.Tick(ctx))
	next, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, next)
	require.NotEqual(t, w.RunID, next.RunID)
	require.Equal(t, []string{"CF"}, next.Route)
	require.Zero(t, next.Configuration.Retries)
	require.Equal(t, 1, next.Progress["CF"].PriorAttempts)
	h.report(t, next, "CF", 0, 200, nil, nil)
	h.finish(t, next)
}

func TestMonitorHostCooldownAppliesAcrossRoutes(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "TestRate1", "Rate", "rate.example.test")
	w := h.start(t)
	first := h.report(t, w, "CF", 0, 429, nil, http.Header{"Retry-After": {"20"}})
	require.NotNil(t, first.Progress.Path.CooldownUntil)
	wait, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "EO", 0))
	require.NoError(t, err)
	require.Empty(t, wait.ID)
	require.Equal(t, "request_interval_deferred", wait.Reason)
	require.True(t, first.Progress.Path.CooldownUntil.Equal(*wait.RetryAt))
	h.now = h.now.Add(21 * time.Second)
	work, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, work)
	h.now = h.now.Add(2 * time.Second)
	work, err = h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, work)
	h.report(t, work, "EO", 0, 200, nil, nil)
	h.finish(t, work)
}

func TestMonitorHostCooldownSupersedesShortSiblingRetry(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "TestBoth1", "Wait", "pair.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"retries":1,"interval_ms":0}'::jsonb WHERE purpose='monitor'`)
	require.NoError(t, err)
	w := h.start(t)
	h.report(t, w, "EO", 0, 502, nil, nil)
	limited := h.report(t, w, "CF", 0, 429, nil, http.Header{"Retry-After": {"20"}})
	wait, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 1))
	require.NoError(t, err)
	require.Equal(t, "request_interval_deferred", wait.Reason)
	require.True(t, limited.Progress.Path.CooldownUntil.Equal(*wait.RetryAt))
}

func TestMonitorExtendedCooldownPreservesRouteBudgets(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "DelayCF01", "Wait", "later.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"retries":3,"retry_base_delay_ms":0,"interval_ms":0}'::jsonb WHERE purpose='monitor'`)
	require.NoError(t, err)
	w := h.start(t)
	h.report(t, w, "CF", 0, 502, nil, nil)
	h.report(t, w, "CF", 1, 502, nil, nil)
	limited := h.report(t, w, "EO", 0, 429, nil, http.Header{"Retry-After": {"360"}})
	require.True(t, limited.Progress.Done)
	gate, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 2))
	require.NoError(t, err)
	require.Empty(t, gate.ID)
	require.Equal(t, "cooldown_deferred", gate.Reason)
	h.finish(t, w)
	h.now = h.now.Add(391 * time.Second)
	_, err = h.repo.Register(ctx, taskprotocol.Instance{Platforms: h.worker.Platforms, InstanceID: h.worker.InstanceID, Protocol: h.worker.Protocol, Version: "integration"})
	require.NoError(t, err)
	require.NoError(t, h.repo.Tick(ctx))
	next, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, next)
	require.Equal(t, []string{"EO", "CF"}, next.Route)
	require.Equal(t, 2, next.Progress["CF"].PriorAttempts)
	require.Equal(t, 1, next.Progress["EO"].PriorAttempts)
	require.False(t, h.report(t, next, "CF", 0, 503, nil, nil).Progress.Done)
	require.True(t, h.report(t, next, "CF", 1, 503, nil, nil).Progress.Done)
	_, err = h.signing.Permit(ctx, next.ID, h.authorization(next, "CF", 2))
	require.Error(t, err)
	require.False(t, h.report(t, next, "EO", 0, 503, nil, nil).Progress.Done)
	require.False(t, h.report(t, next, "EO", 1, 503, nil, nil).Progress.Done)
	require.True(t, h.report(t, next, "EO", 2, 200, nil, nil).Progress.Done)
	h.finish(t, next)
}

func TestMonitorSlashHopMetadata(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	id := insertBlogSite(ctx, t, h.fixture.pool, "SlashEg01", "Slash", "slash.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE site_registry.sites SET base_path='/blog' WHERE id=$1`, id)
	require.NoError(t, err)
	w := h.start(t)
	e := h.report(t, w, "CF", 0, 301, nil, http.Header{"Location": {"/blog/"}})
	require.True(t, e.Continue)
	require.Equal(t, []int{0}, e.Progress.Path.IgnoredRedirects)
	require.Equal(t, []string{"/blog/"}, e.Progress.Path.Redirects)
	e = h.report(t, w, "EO", 0, 302, nil, http.Header{"Location": {"/blog/?destination=private"}})
	require.Empty(t, e.Progress.Path.IgnoredRedirects)
	require.Equal(t, []string{"/blog/"}, e.Progress.Path.Redirects)
}

func TestDeferredMonitorRespectsLifecycle(t *testing.T) {
	for _, action := range []string{"resume", "cancel", "disable", "change_address"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			h := newTaskHarness(t, "monitor")
			id := insertBlogSite(ctx, t, h.fixture.pool, "DelayEO01", "Wait", "wait.example.test")
			_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"retries":1}'::jsonb WHERE purpose='monitor'`)
			require.NoError(t, err)
			w := h.start(t)
			require.Equal(t, 1, w.Configuration.Retries)
			_, err = h.repo.Control(ctx, taskAdministrator, w.RunID, "pause")
			require.NoError(t, err)
			h.report(t, w, "EO", 0, 200, nil, nil)
			limited := h.report(t, w, "CF", 0, 429, nil, http.Header{"Retry-After": {"360"}})
			require.True(t, limited.Progress.Done)
			h.finish(t, w)
			h.now = h.now.Add(391 * time.Second)
			_, err = h.repo.Register(ctx, taskprotocol.Instance{Platforms: h.worker.Platforms, InstanceID: h.worker.InstanceID, Protocol: h.worker.Protocol, Version: "integration"})
			require.NoError(t, err)
			require.NoError(t, h.repo.Tick(ctx))
			assertQueued := func(want int) {
				var count int
				require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT count(*) FROM runtime_cache.monitor_rechecks WHERE target_id=$1`, w.ID).Scan(&count))
				require.Equal(t, want, count)
			}
			assertQueued(1)
			switch action {
			case "cancel":
				_, err = h.repo.Control(ctx, taskAdministrator, w.RunID, "cancel")
				require.NoError(t, err)
			case "disable":
				_, err = h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET enabled=false WHERE purpose='monitor'`)
				require.NoError(t, err)
			case "change_address":
				_, err = h.fixture.pool.Exec(ctx, `UPDATE site_registry.sites SET normalized_host='changed.example.test' WHERE id=$1`, id)
				require.NoError(t, err)
			}
			if action != "cancel" {
				_, err = h.repo.Control(ctx, taskAdministrator, w.RunID, "resume")
				require.NoError(t, err)
			}
			require.NoError(t, h.repo.Tick(ctx))
			assertQueued(0)
			next, err := h.repo.Claim(ctx, h.worker)
			require.NoError(t, err)
			if action == "resume" {
				require.NotNil(t, next)
				require.Equal(t, []string{"CF"}, next.Route)
			} else {
				require.Nil(t, next)
			}
		})
	}
}

func TestScheduledConfirmationWaitsForActiveRun(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "Active001", "Wait", "active.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=parameters||'{"retries":1}'::jsonb WHERE purpose='monitor'`)
	require.NoError(t, err)
	h.schedule.Enabled = true
	h.schedule.Configuration.IntervalSeconds = 60
	s, err := h.repo.Save(ctx, taskAdministrator, h.schedule.ID, h.schedule.ScheduleInput)
	require.NoError(t, err)
	tick := func(at time.Time) {
		h.now = at.UTC()
		_, err := h.repo.Register(ctx, taskprotocol.Instance{Platforms: h.worker.Platforms, InstanceID: h.worker.InstanceID, Protocol: h.worker.Protocol, Version: "integration"})
		require.NoError(t, err)
		require.NoError(t, h.repo.Tick(ctx))
	}
	tick(*s.NextAt)
	w, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, w)
	h.report(t, w, "EO", 0, 200, nil, nil)
	h.report(t, w, "CF", 0, 429, nil, http.Header{"Retry-After": {"360"}})
	h.finish(t, w)
	tick(s.NextAt.Add(time.Minute))
	tick(s.NextAt.Add(391 * time.Second))
	var active string
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT id::text FROM operations.runs WHERE schedule_id=$1 AND state='queued' AND source='scheduled'`, s.ID).Scan(&active))
	_, err = h.repo.Control(ctx, taskAdministrator, active, "cancel")
	require.NoError(t, err)
	tick(h.now)
	next, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, next)
	require.Equal(t, []string{"CF"}, next.Route)
	require.Equal(t, 1, next.Progress["CF"].PriorAttempts)
}
