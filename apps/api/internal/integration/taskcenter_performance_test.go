//go:build integration

package integration_test

import (
	"context"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"

	"heyblog.local/taskprotocol"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type taskQueryCounter struct{ queries int }

func (c *taskQueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.queries++
	return ctx
}

func (*taskQueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestTaskRunsPage(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	// Equal timestamps exercise the ID tie-breaker. Alternate runs have no targets.
	_, err := h.fixture.pool.Exec(ctx, `
		WITH parent AS (INSERT INTO site_registry.sites(short_id,normalized_host,blog_status)
		SELECT 'Page0000'||n, 'page-'||n||'.example.test', 'BLOG' FROM generate_series(1,5) n RETURNING id,short_id) INSERT INTO blog.blogs(id,name) SELECT id,short_id FROM parent;
		INSERT INTO operations.runs(kind,state,snapshot,source,scheduled_at,finished_at,reason)
		SELECT 'monitor','partial_failed','{}','manual',now(),now(),n::text FROM generate_series(1,101) n;
		INSERT INTO operations.targets(run_id,site_id,kind,address,generation,state,usable,finished_at)
		SELECT r.id,s.id,r.kind,'',1,v.state,v.state='succeeded',now()
		FROM operations.runs r CROSS JOIN (VALUES (1,'succeeded'),(2,'failed'),(3,'skipped'),(4,'cancelled'),(5,'timed_out')) v(n,state)
		JOIN site_registry.sites s ON s.short_id='Page0000'||v.n
		WHERE r.reason::int % 2 = 1;
		INSERT INTO operations.runs(kind,snapshot,source,scheduled_at) VALUES ('rss','{}','manual',now())`)
	require.NoError(t, err)
	counter := new(taskQueryCounter)
	cfg := h.fixture.pool.Config()
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	repo := taskcenter.NewRepository(pool, time.Now)
	for _, size := range []int{20, 100} {
		var previous string
		for page := 1; ; page++ {
			counter.queries = 0
			result, err := repo.Runs(ctx, taskcenter.Query{Kind: "monitor", PageSize: size, Page: page})
			require.NoError(t, err)
			require.LessOrEqual(t, counter.queries, 3)
			require.Equal(t, 101, result.Total)
			offset := (page - 1) * size
			require.Len(t, result.Items, min(size, max(0, 101-offset)))
			if len(result.Items) == 0 {
				break
			}
			for i, run := range result.Items {
				if previous != "" {
					require.Less(t, run.ID, previous)
				}
				previous = run.ID
				want := taskprotocol.TaskCounts{}
				actions := []string{"archive"}
				if (offset+i)%2 == 0 {
					actions = []string{"retry", "rerun", "archive"}
					want = taskprotocol.TaskCounts{Total: 5, Succeeded: 1, Failed: 2, Skipped: 1, Cancelled: 1, Usable: 1}
				}
				require.Equal(t, want, run.Counts)
				require.Equal(t, actions, run.AllowedActions)
			}
		}
	}
}

func TestTaskIdleRecovery(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "IdleCheck", "Idle", "idle.example.test")
	w := h.start(t)
	permit, err := h.signing.Permit(ctx, w.ID, h.authorization(w, "EO", 0))
	require.NoError(t, err)
	_, err = h.execution.Finish(ctx, w.ID, taskprotocol.Finish{Fence: h.fence(w), Reason: "interrupted"})
	require.NoError(t, err)

	// Even with all runs and targets finished, reconcile the outstanding authorization.
	_, err = h.repo.WorkerHeartbeat(ctx, h.worker)
	require.NoError(t, err)
	var settled bool
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT a.state='unknown' AND s.unknown
		FROM operations.request_attempts a JOIN operations.request_statistics s ON s.attempt_id=a.id
		WHERE a.id=$1`, permit.ID).Scan(&settled))
	require.True(t, settled)

	// SHARE allows probes but conflicts with even a zero-row recovery UPDATE.
	tx, err := h.fixture.admin.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `LOCK operations.targets, operations.request_attempts IN SHARE MODE`)
	require.NoError(t, err)
	idle, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	h.now = h.now.Add(time.Minute)
	worker, err := h.repo.WorkerHeartbeat(idle, h.worker)
	require.NoError(t, err)
	require.WithinDuration(t, h.now, worker.HeartbeatAt, time.Microsecond)
	require.NoError(t, h.repo.Tick(idle))
	work, err := h.repo.Claim(idle, h.worker)
	require.NoError(t, err)
	require.Nil(t, work)
}
