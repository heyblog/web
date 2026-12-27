//go:build integration

package integration_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"heyblog-api/internal/features/taskcenter"

	"github.com/stretchr/testify/require"
	"heyblog.local/edgerequest"
)

func TestDevelopmentMasterGuardsExistingKeys(t *testing.T) {
	ctx := t.Context()
	fixture := newAuditMigrationFixture(t)
	_, err := fixture.provider.Up(ctx)
	require.NoError(t, err)
	repo := taskcenter.NewRepository(fixture.pool, time.Now)
	path := filepath.Join(t.TempDir(), "master")
	key, err := repo.ResolveSigningMaster(ctx, path, nil)
	require.NoError(t, err)
	var revision int
	require.NoError(t, fixture.pool.QueryRow(ctx, `SELECT revision FROM operations.edge_connections WHERE platform='CF'`).Scan(&revision))
	_, err = repo.WithRuntime(key, true).EdgeGenerate(ctx, "", "CF", revision)
	require.NoError(t, err)
	// Production supplies no file path. Even a pending platform key must be recoverable.
	_, err = repo.ResolveSigningMaster(ctx, "", make([]byte, 32))
	require.ErrorIs(t, err, taskcenter.ErrRestoreMaster)
	_, err = repo.ResolveSigningMaster(ctx, "", nil)
	require.ErrorIs(t, err, taskcenter.ErrRestoreMaster)
	explicit, err := repo.ResolveSigningMaster(ctx, "", key)
	require.NoError(t, err)
	require.Equal(t, key, explicit)
	signing := taskcenter.NewSigning(repo.WithRuntime(key, true), key)
	require.NoError(t, signing.Maintain(ctx))
	reloaded, err := repo.ResolveSigningMaster(ctx, path, nil)
	require.NoError(t, err)
	require.Equal(t, key, reloaded)
	_, err = repo.ResolveSigningMaster(ctx, path, make([]byte, 32))
	require.ErrorIs(t, err, taskcenter.ErrRestoreMaster)
	require.NoError(t, os.Remove(path))
	_, err = repo.ResolveSigningMaster(ctx, path, nil)
	require.ErrorIs(t, err, taskcenter.ErrRestoreMaster)
	require.NoFileExists(t, path)
	restored, err := repo.ResolveSigningMaster(ctx, path, key)
	require.NoError(t, err)
	require.Equal(t, key, restored)
	require.NoFileExists(t, path)
}

func TestMockTargetSkipsWithoutPausing(t *testing.T) {
	ctx := t.Context()
	h := newTaskHarness(t, "monitor")
	insertBlogSite(ctx, t, h.fixture.pool, "MockOut01", "Outside", "blog-37.heyblog.test")
	h.repo = h.repo.WithEdgeRuntime(&edgerequest.Local{Mode: "mock"}, false)
	h.schedule.Enabled = true
	saved, err := h.repo.Save(ctx, taskAdministrator, h.schedule.ID, h.schedule.ScheduleInput)
	require.NoError(t, err)
	for range 3 {
		h.now = h.now.Add(2 * time.Hour)
		require.NoError(t, h.repo.Tick(ctx))
	}
	var skipped, attempts, blocked int
	var enabled bool
	require.NoError(t, h.fixture.pool.QueryRow(ctx, `SELECT enabled,blocked_count,
 (SELECT count(*) FROM operations.targets WHERE state='skipped' AND reason='mock_target' AND sample_started_at IS NULL),
 (SELECT count(*) FROM operations.request_attempts) FROM operations.schedules WHERE id=$1`, saved.ID).Scan(&enabled, &blocked, &skipped, &attempts))
	require.True(t, enabled)
	require.Equal(t, []int{0, 3, 0}, []int{blocked, skipped, attempts})
	// A registered fixture still follows the normal platform readiness rules.
	insertBlogSite(ctx, t, h.fixture.pool, "MockIn001", "Inside", "blog-36.heyblog.test")
	run, err := h.repo.Manual(ctx, taskAdministrator, saved.ID)
	require.NoError(t, err)
	targets, err := h.repo.Targets(ctx, run, taskcenter.Query{})
	require.NoError(t, err)
	require.Len(t, targets.Items, 2)
	var reasons []string
	for _, target := range targets.Items {
		reasons = append(reasons, target.Reason)
	}
	require.ElementsMatch(t, []string{"mock_target", "blocked:no_worker"}, reasons)
}
