//go:build integration

package integration_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"

	"heyblog.local/taskprotocol"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

var taskAdministrator = taskcenter.Actor{System: true}

type taskHarness struct {
	actor     string
	fixture   auditMigrationFixture
	repo      *taskcenter.Repository
	signing   *taskcenter.Signing
	execution *taskcenter.Execution
	worker    taskprotocol.WorkerInput
	now       time.Time
	schedule  taskcenter.Schedule
}

func newTaskHarness(t *testing.T, kind string) *taskHarness {
	t.Helper()
	return taskHarnessWithFixture(t, newAuditMigrationFixture(t), kind)
}
func taskHarnessWithFixture(t *testing.T, fixture auditMigrationFixture, kind string) *taskHarness {
	t.Helper()
	h := &taskHarness{fixture: fixture}
	_, err := h.fixture.provider.Up(t.Context())
	require.NoError(t, err)
	// Start the test clock after migrations. PostgreSQL defaults available_at to now().
	h.now = time.Now().UTC()
	h.repo = taskcenter.NewRepository(h.fixture.pool, func() time.Time { return h.now }).WithRuntime(make([]byte, 32), true)
	h.signing = taskcenter.NewSigning(h.repo, make([]byte, 32))
	require.NoError(t, h.fixture.pool.QueryRow(t.Context(), `INSERT INTO identity.users(email,username,display_name,role) VALUES('signing@example.test','signing_admin','Signing','SYS_ADMIN') RETURNING id::text`).Scan(&h.actor))
	require.NoError(t, h.signing.Maintain(t.Context()))
	pairTaskEdges(t, h.repo, h.fixture.pool, h.actor)
	h.execution = taskcenter.NewExecution(h.repo)
	h.worker = taskprotocol.WorkerInput{Platforms: []string{"CF", "EO"}, InstanceID: uuid.NewString(), Protocol: taskprotocol.ProtocolVersion}
	_, err = h.repo.Register(t.Context(), taskprotocol.Instance{Platforms: []string{"CF", "EO"}, InstanceID: h.worker.InstanceID, Protocol: h.worker.Protocol, Version: "integration"})
	require.NoError(t, err)
	configs, err := h.repo.Configurations(t.Context())
	require.NoError(t, err)
	for _, c := range configs {
		// Keep single-attempt fixtures deterministic. Retry scenarios opt in explicitly.
		c.Parameters.Retries = 0
		c.Parameters.IntervalMS = 0
		_, err = h.repo.SaveConfiguration(t.Context(), taskAdministrator, c.ID, c.RequestConfigInput)
		require.NoError(t, err)
	}
	schedules, err := h.repo.Schedules(t.Context())
	require.NoError(t, err)
	for _, s := range schedules {
		if s.Kind == kind && !s.Builtin {
			h.schedule = s
		}
	}
	return h
}

func (h *taskHarness) start(t *testing.T) *taskprotocol.Work {
	t.Helper()
	h.now = time.Now().UTC().Add(time.Second)
	_, err := h.repo.Manual(t.Context(), taskAdministrator, h.schedule.ID)
	require.NoError(t, err)
	w, err := h.repo.Claim(t.Context(), h.worker)
	require.NoError(t, err)
	require.NotNil(t, w)
	return w
}

func (h *taskHarness) authorization(w *taskprotocol.Work, platform string, retry int) taskprotocol.Authorization {
	return taskprotocol.Authorization{Fence: h.fence(w), RequestKey: fmt.Sprintf("%s:%d:0", platform, retry),
		Platform: platform, URL: w.Address, Method: http.MethodGet, Retry: retry}
}

func (h *taskHarness) fence(w *taskprotocol.Work) taskprotocol.Fence {
	return taskprotocol.Fence{WorkerInput: h.worker, Token: w.Token}
}

func (h *taskHarness) report(t *testing.T, w *taskprotocol.Work, platform string, retry int, status int, body []byte, headers http.Header) taskprotocol.Evaluation {
	t.Helper()
	permit, err := h.signing.Permit(t.Context(), w.ID, h.authorization(w, platform, retry))
	require.NoError(t, err)
	require.NotEmpty(t, permit.ID)
	require.NoError(t, h.repo.Sent(t.Context(), w.ID, taskcenter.Send{Fence: h.fence(w), AttemptID: permit.ID}))
	rawHeaders := map[string][]byte{}
	for name := range headers {
		rawHeaders[name] = []byte(headers.Get(name))
	}
	report := taskprotocol.Report{Fence: h.fence(w), AttemptID: permit.ID, Status: status, Body: body, Headers: rawHeaders, Node: map[string]string{}}
	evaluation, err := h.execution.Report(t.Context(), w.ID, report)
	require.NoError(t, err)
	repeated, err := h.execution.Report(t.Context(), w.ID, report)
	require.NoError(t, err)
	require.Equal(t, evaluation, repeated)
	return evaluation
}

func (h *taskHarness) finish(t *testing.T, w *taskprotocol.Work) taskprotocol.ExecutionResult {
	t.Helper()
	result, err := h.execution.Finish(t.Context(), w.ID, taskprotocol.Finish{Fence: h.fence(w)})
	require.NoError(t, err)
	repeated, err := h.execution.Finish(t.Context(), w.ID, taskprotocol.Finish{Fence: h.fence(w)})
	require.NoError(t, err)
	require.Equal(t, result, repeated)
	return result
}

func pairTaskEdges(t *testing.T, repo *taskcenter.Repository, pool *pgxpool.Pool, actor string) {
	t.Helper()
	// Simulate successful pairing with local fixture keys. No Edge network calls.
	for _, platform := range []string{"CF", "EO"} {
		pending, err := repo.EdgeGenerate(t.Context(), actor, platform, 1)
		require.NoError(t, err)
		_, err = pool.Exec(t.Context(), `UPDATE operations.edge_connections
			SET verified_url='https://edge.example.test/v1/execute', verified_key_id=pending_key_id,
			last_check_at=now()-interval '1 minute',last_check_ok=true,verified_until=now()+interval '5 minutes' WHERE platform=$1`, platform)
		require.NoError(t, err)
		_, err = repo.EdgeActivate(t.Context(), actor, platform, pending.Revision)
		require.NoError(t, err)
	}
}
