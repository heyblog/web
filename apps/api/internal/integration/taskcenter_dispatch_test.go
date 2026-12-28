//go:build integration

package integration_test

import (
	"heyblog-api/internal/features/monitoring"
	"heyblog-api/internal/features/siteaudit"
	"heyblog-api/internal/features/taskcenter"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"heyblog.local/taskprotocol"
)

func TestTaskPrerequisiteRetriesPauseOnlyAutomaticBatches(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "RetryStop", "Retry", "retry.example.test")
	insertBlogSite(ctx, t, h.fixture.pool, "RetryMore", "Retry", "more.example.test")
	_, err := h.fixture.pool.Exec(ctx, `UPDATE operations.request_configs SET parameters=jsonb_set(parameters,'{retries}','2') WHERE purpose='monitor'`)
	require.NoError(t, err)
	h.schedule.Enabled = true
	schedule, err := h.repo.Save(ctx, taskAdministrator, h.schedule.ID, h.schedule.ScheduleInput)
	require.NoError(t, err)
	h.now = schedule.NextAt.Add(time.Second)
	_, err = h.repo.Manual(ctx, taskAdministrator, schedule.ID)
	require.NoError(t, err)
	read := func() taskcenter.Schedule {
		list, err := h.repo.Schedules(ctx)
		require.NoError(t, err)
		for _, s := range list {
			if s.ID == schedule.ID {
				return s
			}
		}
		t.Fatal("schedule missing")
		return taskcenter.Schedule{}
	}
	require.Zero(t, read().BlockedCount)
	var scheduledID string
	for attempt := 1; attempt <= 3; attempt++ {
		require.NoError(t, h.repo.Tick(ctx))
		require.NoError(t, h.repo.Tick(ctx))
		runs, err := h.repo.Runs(ctx, taskcenter.Query{Schedule: schedule.ID})
		require.NoError(t, err)
		require.Len(t, runs.Items, 1)
		if attempt == 1 {
			scheduledID = runs.Items[0].ID
		}
		require.Equal(t, scheduledID, runs.Items[0].ID)
		s := read()
		require.Equal(t, attempt, s.BlockedCount)
		require.Contains(t, s.BlockedReason, "no_worker")
		require.NotNil(t, s.BlockedAt)
		require.Equal(t, attempt < 3, s.Enabled)
		h.now = h.now.Add(6 * time.Second)
	}
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	require.NoError(t, h.repo.Tick(ctx))
	work, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, work)
	s := read()
	s.Enabled = true
	enabled, err := h.repo.Save(ctx, taskAdministrator, s.ID, s.ScheduleInput)
	require.NoError(t, err)
	require.Zero(t, enabled.BlockedCount)
	require.NotNil(t, enabled.NextAt)
}

func TestTaskSingleRouteAndExcludedSample(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "SingleOne", "Single", "single.example.test")
	first := h.start(t)
	h.report(t, first, "CF", 0, 503, nil, nil)
	h.report(t, first, "EO", 0, 200, nil, nil)
	h.finish(t, first)
	summary, err := h.repo.Monitoring(ctx, "SingleOne")
	require.NoError(t, err)
	require.Equal(t, "CN", *summary.AccessScope)
	require.Equal(t, "OK", *summary.Status)
	h.worker.Platforms = []string{"EO"}
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	insertBlogSite(ctx, t, h.fixture.pool, "DualOther", "Dual", "other.example.test")
	single := h.start(t)
	require.Equal(t, []string{"EO"}, single.Route)
	h.report(t, single, "EO", 0, 503, nil, nil)
	h.finish(t, single)
	run, err := h.repo.Runs(ctx, taskcenter.Query{})
	require.NoError(t, err)
	require.Equal(t, taskprotocol.PartialFailed, run.Items[0].State)
	exceptions, err := h.repo.Runs(ctx, taskcenter.Query{State: "exceptional", Archived: "false"})
	require.NoError(t, err)
	require.Equal(t, 1, exceptions.Total)
	require.Equal(t, single.RunID, exceptions.Items[0].ID)
	overview, err := h.repo.Overview(ctx)
	require.NoError(t, err)
	require.Len(t, overview.Recent, 1)
	require.Equal(t, single.RunID, overview.Recent[0].ID)
	summary, err = h.repo.Monitoring(ctx, "SingleOne")
	require.NoError(t, err)
	require.Equal(t, 2, summary.HealthSamples)
	require.Equal(t, 1, summary.ScopeSamples)
	require.Equal(t, "EO", summary.Rounds[0].SinglePlatform)
	h.worker.Platforms = []string{"CF", "EO"}
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	c := h.schedule.Configuration
	c.Scope, c.SiteIDs, c.ForceDual, c.ExcludeSample = "selected", []string{summary.Site.ID}, true, true
	_, err = h.repo.Create(ctx, taskAdministrator, taskcenter.ManualInput{Kind: "monitor", Configuration: c})
	require.NoError(t, err)
	h.now = h.now.Add(time.Second)
	w, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, w)
	require.Len(t, w.Route, 2)
	h.report(t, w, "CF", 0, 200, nil, nil)
	h.report(t, w, "EO", 0, 200, nil, nil)
	h.finish(t, w)
	after, err := h.repo.Monitoring(ctx, "SingleOne")
	require.NoError(t, err)
	require.Equal(t, summary.Rounds, after.Rounds)
	require.Equal(t, summary.LastCheckedAt, after.LastCheckedAt)
	require.Equal(t, w.ID, after.Latest.ID)
	// Ten definite single-route failures must reopen dual checks even with a stable CN scope.
	service := monitoring.New(h.fixture.pool)
	for i := 1; i <= 9; i++ {
		require.NoError(t, service.Record(ctx, monitoring.Round{SiteID: summary.Site.ID, Generation: 1, ID: time.Duration(i).String(), StartedAt: h.now.Add(time.Duration(i) * time.Second), CN: monitoring.Fail, GL: monitoring.Unknown, SinglePlatform: "EO"}))
	}
	after, err = h.repo.Monitoring(ctx, "SingleOne")
	require.NoError(t, err)
	require.Equal(t, "DOWN", *after.Status)
	require.Equal(t, "CN", *after.AccessScope)
	c.ForceDual, c.ExcludeSample = false, false
	_, err = h.repo.Create(ctx, taskAdministrator, taskcenter.ManualInput{Kind: "monitor", Configuration: c})
	require.NoError(t, err)
	w, err = h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, w)
	require.Len(t, w.Route, 2)
}

func TestTaskAuditAddressChecks(t *testing.T) {
	ctx := t.Context()
	f := newAuditPersistenceFixture(t)
	h := taskHarnessWithFixture(t, f.auditMigrationFixture, "monitor")
	next := func() *taskprotocol.Work {
		h.now = h.now.Add(time.Second)
		require.NoError(t, h.repo.Tick(ctx))
		w, err := h.repo.Claim(ctx, h.worker)
		require.NoError(t, err)
		require.NotNil(t, w)
		require.Len(t, w.Route, 2)
		h.report(t, w, "CF", 0, 503, nil, nil)
		h.report(t, w, "EO", 0, 503, nil, nil)
		h.finish(t, w)
		return w
	}
	// Approval before dispatch invalidates the candidate.
	require.NoError(t, h.repo.Tick(ctx))
	first := next()
	require.False(t, first.Configuration.ExcludeSample)
	summary, err := h.repo.Monitoring(ctx, f.site.ShortID)
	require.NoError(t, err)
	require.Equal(t, "DOWN", *summary.Status)
	require.Equal(t, "NONE", *summary.AccessScope)
	f.input.Site.URL = "https://updated.example.test"
	pending, err := f.service.Submit(ctx, siteaudit.ActionUpdate, f.site.ShortID, f.input)
	require.NoError(t, err)
	candidate := next()
	require.True(t, candidate.SameOrigin)
	require.True(t, candidate.Configuration.ExcludeSample)
	require.Equal(t, "https://updated.example.test/", candidate.Address)
	after, err := h.repo.Monitoring(ctx, f.site.ShortID)
	require.NoError(t, err)
	require.Equal(t, summary.Rounds, after.Rounds)
	_, err = f.service.Review(ctx, f.reviewer, siteaudit.ReviewInput{AuditID: pending.AuditID, Decision: siteaudit.DecisionApprove, ExpectedSiteRevision: f.site.Revision})
	require.NoError(t, err)
	approved := next()
	require.Equal(t, candidate.Address, approved.Address)
	require.False(t, approved.Configuration.ExcludeSample)
	after, err = h.repo.Monitoring(ctx, f.site.ShortID)
	require.NoError(t, err)
	require.Len(t, after.Rounds, 1)
	require.Equal(t, approved.RunID, *after.Rounds[0].RunID)
	f.input.Site.Summary = "Metadata only"
	_, err = f.service.Submit(ctx, siteaudit.ActionUpdate, f.site.ShortID, f.input)
	require.NoError(t, err)
	require.NoError(t, h.repo.Tick(ctx))
	w, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, w)
}
