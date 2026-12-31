//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"heyblog.local/taskprotocol"
)

func TestEdgeChainWorkerHTTP(t *testing.T) {
	h := newTaskHarness(t, "monitor")
	ctx := t.Context()
	insertBlogSite(ctx, t, h.fixture.pool, "HttpTsk01", "Example", "blog.example.test")
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: h.repo, Signing: h.signing, Execution: h.execution, Redis: newIntegrationRedis(t), WebToken: "web-token", WorkerToken: "worker-token"})
	post := func(path string, body, output any) {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/internal/v1/tasks/"+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer worker-token")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, 200, res.Code, "%s: %s", path, res.Body.String())
		if output != nil {
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), output))
		}
	}
	post("register", taskprotocol.Instance{InstanceID: h.worker.InstanceID, Protocol: h.worker.Protocol, Platforms: h.worker.Platforms, Version: "integration"}, nil)
	var empty *taskprotocol.Work
	post("claim", h.worker, &empty)
	require.Nil(t, empty)
	h.now = time.Now().UTC().Add(time.Second)
	run, err := h.repo.Manual(ctx, taskAdministrator, h.schedule.ID)
	require.NoError(t, err)
	var work taskprotocol.Work
	post("claim", h.worker, &work)
	require.Equal(t, run, work.RunID)
	path := "targets/" + work.ID + "/"
	for _, p := range work.Route {
		var permit taskprotocol.Permit
		post(path+"authorize", h.authorization(&work, p, 0), &permit)
		token := string(permit.Headers[http.CanonicalHeaderKey("X-HeyBlog-Proof")])
		require.NotEmpty(t, token)
		require.Equal(t, "HeyBlogBot/1.0 (purpose=monitor; edge="+p+"; +https://www.heyblog.net/request-signing) HeyBlog-Proof/"+token, string(permit.Headers["User-Agent"]))
		post(path+"sent", taskcenter.Send{Fence: h.fence(&work), AttemptID: permit.ID}, nil)
		report := taskprotocol.Report{Fence: h.fence(&work), AttemptID: permit.ID, Status: 200, PlatformStatus: 200, Body: []byte{}, Headers: map[string][]byte{}, Node: map[string]string{}}
		if p == "CF" {
			report.Diagnostics = &taskprotocol.Diagnostics{TransportStage: "response", TransportMS: 50}
			report.Status = 0
			report.PlatformStatus = 429
			report.ErrorKind = "platform"
			report.Reason = "platform_rate_limited"
		}
		post(path+"report", report, nil)
	}
	post(path+"finish", taskprotocol.Finish{Fence: h.fence(&work)}, nil)
	summary, err := h.repo.Monitoring(ctx, "HttpTsk01")
	require.NoError(t, err)
	require.Len(t, summary.Rounds, 1)
	require.Equal(t, "UNKNOWN", summary.Rounds[0].GL)
	require.Equal(t, "OK", summary.Rounds[0].CN)
	require.Equal(t, 1, summary.HealthSamples)
	require.Zero(t, summary.ScopeSamples)
	require.Equal(t, run, *summary.Rounds[0].RunID)
	require.Equal(t, "partial_failed", summary.Latest.State)
	filter := taskcenter.Query{Site: "HttpTsk01", Platform: "CF", Outcome: "UNKNOWN", Reason: "platform_rate_limited"}
	attempts, err := h.repo.Attempts(ctx, run, filter)
	require.NoError(t, err)
	require.Len(t, attempts.Items, 1)
	require.Contains(t, attempts.Items[0].UserAgent, "HeyBlog-Proof/<redacted>")
	require.Equal(t, 429, attempts.Items[0].Meta.PlatformStatus)
	require.Zero(t, attempts.Items[0].Meta.Status)
	require.Equal(t, "response", attempts.Items[0].Meta.Diagnostics.TransportStage)
	require.False(t, attempts.Items[0].Meta.Consumed)
	require.NotNil(t, attempts.Items[0].Meta.CooldownUntil)
	targets, err := h.repo.Targets(ctx, run, filter)
	require.NoError(t, err)
	require.Len(t, targets.Items, 1)
	ready, err := h.repo.Readiness(ctx)
	require.NoError(t, err)
	require.Contains(t, ready.Platforms[0].Reasons, "cf_backoff")
}

func TestEdgeChainRequiresDualWorkerAndManualRetry(t *testing.T) {
	h := newTaskHarness(t, "monitor")
	ctx := t.Context()
	insertBlogSite(ctx, t, h.fixture.pool, "DualReq01", "Monitor", "example.test")
	h.now = h.now.Add(time.Second)
	single := h.worker
	single.Platforms = []string{"CF"}
	_, err := h.repo.WorkerHeartbeat(ctx, single)
	require.NoError(t, err)
	blocked := func(code string) string {
		t.Helper()
		run, err := h.repo.Manual(ctx, taskAdministrator, h.schedule.ID)
		require.NoError(t, err)
		targets, err := h.repo.Targets(ctx, run, taskcenter.Query{})
		require.NoError(t, err)
		require.Len(t, targets.Items, 1)
		require.Equal(t, "failed", targets.Items[0].State)
		require.Contains(t, targets.Items[0].Reason, code)
		return run
	}
	blocked("missing_eo")
	_, err = h.repo.Register(ctx, taskprotocol.Instance{InstanceID: uuid.NewString(), Protocol: h.worker.Protocol, Platforms: []string{"EO"}, Version: "integration"})
	require.NoError(t, err)
	run := blocked("no_dual_worker")
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	w, err := h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.Nil(t, w)
	summary, err := h.repo.Monitoring(ctx, "DualReq01")
	require.NoError(t, err)
	require.Empty(t, summary.Rounds)
	retry, err := h.repo.Retry(ctx, taskAdministrator, run, "failed")
	require.NoError(t, err)
	w, err = h.repo.Claim(ctx, h.worker)
	require.NoError(t, err)
	require.NotNil(t, w)
	require.Equal(t, retry, w.RunID)
	parent, err := h.repo.Control(ctx, taskAdministrator, run, "archive")
	require.NoError(t, err)
	require.Empty(t, parent.RetryRunIDs)
	require.Equal(t, &taskcenter.RunOrigin{Type: "schedule", ID: h.schedule.ID, Selection: "configured"}, parent.Origin)
	var key string
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT id::text FROM operations.signing_keys WHERE state='active'`).Scan(&key))
	require.NoError(t, h.signing.Transition(ctx, h.actor, key, "revoke"))
	blocked("signing_revoked")
}

func TestEdgeChainBlogEligibility(t *testing.T) {
	for _, kind := range []string{"monitor", "rss"} {
		t.Run(kind, func(t *testing.T) {
			h := newTaskHarness(t, kind)
			ctx := t.Context()
			insertSite(ctx, t, h.fixture.pool, "Unreview1", "Other", "other.example.test")
			for _, v := range []string{"VISIBLE", "HIDDEN", "REMOVED"} {
				id := insertBlogSite(ctx, t, h.fixture.pool, "B"+v+"00000000"[:8-len(v)], v, strings.ToLower(v)+".example.test")
				if kind == "rss" {
					_, err := h.fixture.pool.Exec(ctx, `INSERT INTO blog.site_feeds(site_id,name,location_type,url_ref,url_key,format,is_enabled,is_default)
 VALUES($1,'RSS','RELATIVE','/feed.xml','/feed.xml','RSS',true,true)`, id)
					require.NoError(t, err)
				}
				if v != "VISIBLE" {
					_, err := h.fixture.pool.Exec(ctx, `UPDATE site_registry.sites SET visibility=$2,visibility_reason='test' WHERE id=$1`, id, v)
					require.NoError(t, err)
				}
			}
			blogs, err := h.repo.Blogs(ctx, taskcenter.BlogQuery{IncludeHidden: true})
			require.NoError(t, err)
			require.Equal(t, 2, blogs.Total)
			h.now = h.now.Add(time.Second)
			yes := true
			for _, override := range []*bool{nil, &yes} {
				run, err := h.repo.ManualWithScope(ctx, taskAdministrator, h.schedule.ID, override)
				require.NoError(t, err)
				targets, err := h.repo.Targets(ctx, run, taskcenter.Query{})
				require.NoError(t, err)
				want := 1
				if override != nil {
					want = 2
				}
				require.Equal(t, want, targets.Total)
				_, err = h.repo.Control(ctx, taskAdministrator, run, "cancel")
				require.NoError(t, err)
			}
		})
	}
}

func TestEdgeChainBlockedBetweenPermitAndSend(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "StaleWrk1", "Blog", "stale.example.test")
	w := h.start(t)
	permit, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "EO", 0))
	require.NoError(t, err)
	require.NoError(t, h.repo.Drain(ctx, taskAdministrator, h.worker.InstanceID, true))
	require.Error(t, h.repo.Sent(ctx, w.ID, taskcenter.Send{Fence: h.fence(w), AttemptID: permit.ID}))
	targets, err := h.repo.Targets(ctx, w.RunID, taskcenter.Query{})
	require.NoError(t, err)
	require.Equal(t, "blocked:no_worker", targets.Items[0].Reason)
	require.Nil(t, targets.Items[0].SampleStartedAt)
}

func TestEdgeChainRedirectPrivacyAndLateEligibility(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	id := insertBlogSite(ctx, t, h.fixture.pool, "StaleUrl1", "Blog", "redirect.example.test")
	w := h.start(t)
	evaluation := h.report(t, w, "EO", 0, 302, nil, http.Header{"Location": {"/next?private=secret"}})
	require.True(t, evaluation.Continue)
	page, err := h.repo.Attempts(ctx, w.RunID, taskcenter.Query{})
	require.NoError(t, err)
	data, err := json.Marshal(page)
	require.NoError(t, err)
	require.NotContains(t, string(data), "secret")
	require.NotContains(t, string(data), "pending")
	permit, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "CF", 0))
	require.NoError(t, err)
	require.NoError(t, h.repo.Sent(ctx, w.ID, taskcenter.Send{Fence: h.fence(w), AttemptID: permit.ID}))
	_, err = h.fixture.pool.Exec(ctx, `UPDATE site_registry.sites SET visibility='HIDDEN',visibility_reason='test' WHERE id=$1`, id)
	require.NoError(t, err)
	_, err = h.execution.Report(ctx, w.ID, taskprotocol.Report{Fence: h.fence(w), AttemptID: permit.ID, Status: 200})
	require.Error(t, err)
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	summary, err := h.repo.Monitoring(ctx, "StaleUrl1")
	require.NoError(t, err)
	require.Empty(t, summary.Rounds)
	require.Equal(t, "skipped", summary.Latest.State)
}
