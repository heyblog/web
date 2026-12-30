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
	first := h.report(t, w, "CF", 0, 429, nil, http.Header{"Retry-After": {"12"}})
	require.Equal(t, h.now.Add(12*time.Second), *first.Progress.RetryAt)
	wait, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 1))
	require.NoError(t, err)
	require.Empty(t, wait.ID)
	require.Equal(t, "request_interval", wait.Reason)
	h.report(t, w, "EO", 0, 200, nil, nil)
	wait, err = h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 1))
	require.NoError(t, err)
	require.Equal(t, "request_interval_deferred", wait.Reason)
	require.Equal(t, *first.Progress.RetryAt, *wait.RetryAt)
	before, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, before)

	// After a new lease only the failed route retries. The fixed delay
	// remains seven seconds even on the second retry.
	h.now = h.now.Add(12 * time.Second)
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
	require.EqualValues(t, 12000, *history.Items[1].RetryWaitMS)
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
