//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"github.com/stretchr/testify/require"
	"heyblog.local/taskprotocol"
)

func taskLaunchClient(t *testing.T, h *taskHarness) func(path, key string, body any, status int, result any) {
	t.Helper()
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo,
		Auth: taskRouteActor{auth.User{ID: h.actor, Role: auth.RoleSysAdmin}}, WebToken: "web-token"})
	return func(path, key string, body any, status int, result any) {
		t.Helper()
		method := http.MethodGet
		var data []byte
		if body != nil {
			method = http.MethodPost
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			data = raw
		}
		req := httptest.NewRequest(method, "/api/web/management/tasks/"+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		req.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		require.Equal(t, status, response.Code, response.Body.String())
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), result))
	}
}

func TestTaskDisplayAssociations(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	request := taskLaunchClient(t, h)
	first := insertBlogSite(ctx, t, h.fixture.pool, "Select001", "First", "first.example.test")
	second := insertBlogSite(ctx, t, h.fixture.pool, "Select002", "Second", "second.example.test")
	cfg := h.schedule.ScheduleInput
	cfg.Configuration.Scope = "selected"
	cfg.Configuration.SiteIDs = []string{first.String(), second.String(), "11111111-1111-4111-8111-111111111111"}
	s, err := h.repo.Save(ctx, taskAdministrator, h.schedule.ID, cfg)
	require.NoError(t, err)
	names := map[string]string{first.String(): "First", second.String(): "Second"}
	var schedules []taskcenter.Schedule
	request("schedules?resolve_sites="+s.ID, "", nil, 200, &schedules)
	var resolved map[string]string
	for _, schedule := range schedules {
		if schedule.ID == s.ID {
			resolved = schedule.SiteNames
		} else {
			require.Nil(t, schedule.SiteNames)
		}
	}
	require.Equal(t, names, resolved)
	var accepted struct{ ID string }
	request("schedules/"+s.ID+"/run", "display", map[string]any{}, 200, &accepted)
	var run taskcenter.Run
	request("runs/"+accepted.ID, "", nil, 200, &run)
	require.Nil(t, run.SiteNames)
	require.Equal(t, s.Name, run.ScheduleName)
	request("runs/"+accepted.ID+"?resolve_sites=true", "", nil, 200, &run)
	require.Equal(t, names, run.SiteNames)
	actor := &taskcenter.EventActor{DisplayName: "Signing", Username: "signing_admin"}
	var events taskcenter.Page[taskcenter.TaskEvent]
	request("runs/"+accepted.ID+"/events", "", nil, 200, &events)
	require.NotEmpty(t, events.Items)
	require.Equal(t, actor, events.Items[0].Actor)
	edge, err := h.repo.EdgeEvents(ctx, "CF")
	require.NoError(t, err)
	require.NotEmpty(t, edge)
	require.Equal(t, actor, edge[0].Actor)
}

func TestTaskManualScheduleLaunch(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	request := taskLaunchClient(t, h)
	h.schedule.Enabled = true
	schedule, err := h.repo.Save(ctx, taskAdministrator, h.schedule.ID, h.schedule.ScheduleInput)
	require.NoError(t, err)
	h.now = schedule.NextAt.Add(time.Second)
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)

	var revision int
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT revision FROM operations.request_configs WHERE id=$1`, schedule.Configuration.RequestConfigID).Scan(&revision))
	path := "schedules/" + schedule.ID + "/run"
	var problem httpapi.Problem
	request(path, "launch", map[string]int{"revision": schedule.Revision + 1}, 409, &problem)
	require.Equal(t, "source_changed", problem.Code)
	request(path, "launch", map[string]int{"request_config_revision": revision + 1}, 409, &problem)
	require.Equal(t, "source_changed", problem.Code)
	params := map[string]any{"revision": schedule.Revision, "request_config_revision": revision, "exclude_sample": true}
	request(path, "launch", params, 409, &problem)
	require.Equal(t, "no_eligible_targets", problem.Code)
	c := schedule.Configuration
	c.Headers, c.SiteIDs = map[string]string{}, []string{}
	stale := revision + 1
	request("runs", "launch", taskcenter.ManualInput{Kind: "monitor", Configuration: c, RequestConfigRevision: &stale}, 409, &problem)
	require.Equal(t, "source_changed", problem.Code)
	request("runs", "launch", taskcenter.ManualInput{Kind: "monitor", Configuration: c}, 409, &problem)
	require.Equal(t, "no_eligible_targets", problem.Code)
	runs, err := h.repo.Runs(ctx, taskcenter.Query{})
	require.NoError(t, err)
	require.Zero(t, runs.Total)

	// Failed launches leave no receipt. Replaying a successful request returns its independent run.
	insertBlogSite(ctx, t, h.fixture.pool, "Manual001", "Manual", "manual.example.test")
	var accepted, replay struct{ ID string }
	request(path, "launch", params, 200, &accepted)
	request(path, "launch", params, 200, &replay)
	require.Equal(t, accepted, replay)
	var manual taskcenter.Run
	request("runs/"+accepted.ID, "", nil, 200, &manual)
	require.Equal(t, &taskcenter.RunOrigin{Type: "schedule", ID: schedule.ID, Selection: "configured"}, manual.Origin)
	require.Nil(t, manual.ScheduleID)
	require.Equal(t, "manual", manual.Source)
	require.True(t, manual.Snapshot.ExcludeSample)
	beforeTick, err := h.repo.Schedules(ctx)
	require.NoError(t, err)
	require.Contains(t, beforeTick, schedule)

	// A scheduled occurrence can start alongside manual runs in either order.
	require.NoError(t, h.repo.Tick(ctx))
	other, err := h.repo.Manual(ctx, taskAdministrator, schedule.ID)
	require.NoError(t, err)
	require.NotEqual(t, manual.ID, other)
	runs, err = h.repo.Runs(ctx, taskcenter.Query{})
	require.NoError(t, err)
	require.Equal(t, 3, runs.Total)
	scheduled, err := h.repo.Runs(ctx, taskcenter.Query{Schedule: schedule.ID})
	require.NoError(t, err)
	require.Len(t, scheduled.Items, 1)
	require.Equal(t, "scheduled", scheduled.Items[0].Source)
	require.Equal(t, taskprotocol.Queued, scheduled.Items[0].State)
	require.Equal(t, schedule.Configuration.ExcludeSample, scheduled.Items[0].Snapshot.ExcludeSample)
	// A second due occurrence still skips the active scheduled run.
	next, err := schedule.Configuration.Next(h.now)
	require.NoError(t, err)
	h.now = next.Add(time.Second)
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	require.NoError(t, h.repo.Tick(ctx))
	afterTick, err := h.repo.Runs(ctx, taskcenter.Query{Schedule: schedule.ID})
	require.NoError(t, err)
	require.Len(t, afterTick.Items, 1)
	require.Equal(t, scheduled.Items[0].ID, afterTick.Items[0].ID)
	first, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, first)
	second, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, second, "the same site and kind must remain mutually exclusive")

	// An incomplete stored selection must never become an all-blog launch.
	_, err = h.fixture.pool.Exec(ctx, `UPDATE operations.schedules SET configuration=(configuration-'site_ids')||'{"scope":"selected"}' WHERE id=$1`, schedule.ID)
	require.NoError(t, err)
	_, err = h.repo.Manual(ctx, taskAdministrator, schedule.ID)
	require.ErrorContains(t, err, "no_eligible_targets")
}

func TestTaskManualRetrySelection(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	request := taskLaunchClient(t, h)
	for _, suffix := range []string{"1", "2", "3", "4"} {
		insertBlogSite(ctx, t, h.fixture.pool, "Source00"+suffix, "Source "+suffix, "source"+suffix+".example.test")
	}
	source, err := h.repo.Manual(ctx, taskAdministrator, h.schedule.ID)
	require.NoError(t, err)
	_, err = h.repo.Control(ctx, taskAdministrator, source, "cancel")
	require.NoError(t, err)
	_, err = h.fixture.pool.Exec(ctx, `UPDATE operations.targets t SET state=CASE s.short_id
		WHEN 'Source001' THEN 'timed_out' WHEN 'Source002' THEN 'cancelled'
		WHEN 'Source003' THEN 'succeeded' ELSE 'failed' END
		FROM site_registry.sites s WHERE s.id=t.site_id AND t.run_id=$1`, source)
	require.NoError(t, err)
	_, err = h.fixture.pool.Exec(ctx, `UPDATE site_registry.sites SET visibility=CASE short_id WHEN 'Source001' THEN 'HIDDEN' ELSE 'REMOVED' END,
		visibility_reason='test' WHERE short_id IN ('Source001','Source004')`)
	require.NoError(t, err)
	insertBlogSite(ctx, t, h.fixture.pool, "Source005", "New", "new.example.test")
	path := "runs/" + source
	var problem httpapi.Problem
	request(path+"/retry", "failed", map[string]string{"selection": "failed"}, 409, &problem)
	require.Equal(t, "no_eligible_targets", problem.Code)

	for _, tc := range []struct {
		action, selection, event string
		targets                  []string
	}{
		{"retry", "failed", "retry_failed", []string{"Source001"}},
		{"retry", "unfinished", "retry_unfinished", []string{"Source001", "Source002"}},
		{"rerun", "all", "rerun_all", []string{"Source001", "Source002", "Source003"}},
	} {
		params := map[string]any{"selection": tc.selection, "include_hidden": true, "exclude_sample": true, "force_dual": true}
		var accepted, replay struct{ ID string }
		request(path+"/"+tc.action, tc.selection, params, 200, &accepted)
		request(path+"/"+tc.action, tc.selection, params, 200, &replay)
		require.Equal(t, accepted, replay)
		var detail taskcenter.Run
		request("runs/"+accepted.ID, "", nil, 200, &detail)
		require.NotEqual(t, source, detail.ID)
		require.Equal(t, &detail.ID, detail.RootRunID)
		require.Nil(t, detail.ParentRunID)
		require.Zero(t, detail.RetryNumber)
		require.Equal(t, tc.action, detail.Source)
		require.Equal(t, &taskcenter.RunOrigin{Type: "run", ID: source, Selection: tc.selection}, detail.Origin)
		require.True(t, detail.Snapshot.IncludeHidden && detail.Snapshot.ExcludeSample && detail.Snapshot.ForceDual)
		require.Equal(t, len(tc.targets), detail.Counts.Total)
		targets, err := h.repo.Targets(ctx, detail.ID, taskcenter.Query{})
		require.NoError(t, err)
		var actual []string
		for _, target := range targets.Items {
			actual = append(actual, target.ShortID)
		}
		require.ElementsMatch(t, tc.targets, actual)
		events, err := h.repo.Events(ctx, detail.ID, taskcenter.Query{})
		require.NoError(t, err)
		require.Equal(t, tc.event, events.Items[0].Action)
		require.Equal(t, &source, events.Items[0].EntityID)
	}
	var original taskcenter.Run
	request(path, "", nil, 200, &original)
	require.Empty(t, original.RetryRunIDs)
	require.False(t, original.Snapshot.IncludeHidden || original.Snapshot.ExcludeSample || original.Snapshot.ForceDual)
	runs, err := h.repo.Runs(ctx, taskcenter.Query{})
	require.NoError(t, err)
	require.Equal(t, 4, runs.Total)

	// Existing historical child records remain readable without converting their chain.
	var child string
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `INSERT INTO operations.runs(kind,state,snapshot,source,scheduled_at,root_run_id,parent_run_id,retry_number)
		VALUES('monitor','failed','{}','retry',now(),$1,$1,1) RETURNING id::text`, source).Scan(&child))
	request(path, "", nil, 200, &original)
	require.Equal(t, []string{child}, original.RetryRunIDs)
	var legacy taskcenter.Run
	request("runs/"+child, "", nil, 200, &legacy)
	require.Nil(t, legacy.Origin)
	require.Equal(t, &source, legacy.ParentRunID)
	require.Equal(t, 1, legacy.RetryNumber)
}

func TestTaskManualRerunPreservesFeedIdentity(t *testing.T) {
	ctx := t.Context()
	h, w, feedID := newFeedTask(t)
	h.report(t, w, w.Route[0], 0, 200, validTaskFeed, nil)
	h.finish(t, w)
	_, err := h.repo.Retry(ctx, taskAdministrator, w.RunID, "failed")
	require.ErrorContains(t, err, "no_eligible_targets")
	_, err = h.fixture.pool.Exec(ctx, `UPDATE blog.site_feeds SET is_enabled=false,is_default=false WHERE id=$1`, feedID)
	require.NoError(t, err)
	_, err = h.fixture.pool.Exec(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,format,is_enabled,is_default)
		SELECT site_id,'New','RELATIVE','/new.xml','/new.xml','RSS',true,true FROM blog.site_feeds WHERE id=$1`, feedID)
	require.NoError(t, err)
	_, err = h.repo.Retry(ctx, taskAdministrator, w.RunID, "all")
	require.ErrorContains(t, err, "no_eligible_targets")
	runs, err := h.repo.Runs(ctx, taskcenter.Query{})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.NotContains(t, runs.Items[0].AllowedActions, "retry")
}

func TestTaskAutomaticRequestRetryUsesRunSnapshot(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "AutoRetry", "Retry", "retry.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=jsonb_set(parameters,'{retries}','1') WHERE purpose='monitor'`)
	require.NoError(t, err)
	w := h.start(t)
	_, err = h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=jsonb_set(parameters,'{retries}','0') WHERE purpose='monitor'`)
	require.NoError(t, err)
	first := h.report(t, w, "CF", 0, 503, nil, nil)
	require.NotNil(t, first.Progress.RetryAt)
	require.Equal(t, h.now.Add(time.Second), *first.Progress.RetryAt)
	h.now = *first.Progress.RetryAt
	h.report(t, w, "CF", 1, 200, nil, nil)
	h.report(t, w, "EO", 0, 200, nil, nil)
	h.finish(t, w)
	runs, err := h.repo.Runs(ctx, taskcenter.Query{})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.Equal(t, w.RunID, runs.Items[0].ID)
	require.Equal(t, 1, runs.Items[0].Counts.Succeeded)
	attempts, err := h.repo.Attempts(ctx, w.RunID, taskcenter.Query{Platform: "CF"})
	require.NoError(t, err)
	require.Len(t, attempts.Items, 2)
	for _, attempt := range attempts.Items {
		require.Equal(t, &w.ID, attempt.TargetID)
	}
	_, err = h.repo.Retry(ctx, taskAdministrator, w.RunID, "all")
	require.NoError(t, err)
	stats, err := h.repo.Stats(ctx, taskcenter.Query{})
	require.NoError(t, err)
	require.Len(t, stats, 2)
	require.EqualValues(t, 1, stats[0].Retries+stats[1].Retries)
}
