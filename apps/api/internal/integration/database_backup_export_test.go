//go:build integration

package integration_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/features/databasebackup"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// Interleave real operations on independent connections at transaction
// boundaries and during export, without relying on relative query speeds.
type backupTrace struct {
	beforeBegin func()
	duringRead  func(context.Context)
}

func (trace *backupTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	if trace.beforeBegin != nil && strings.HasPrefix(strings.ToLower(query.SQL), "begin") {
		trace.beforeBegin()
		trace.beforeBegin = nil
	}
	if trace.duringRead != nil && strings.Contains(query.SQL, "backup_table_rows") {
		trace.duringRead(ctx)
		trace.duringRead = nil
	}
	return ctx
}
func (*backupTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestDatabaseBackupExportExclusion(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.Up(ctx)
	require.NoError(t, err)
	var actor string
	require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
 VALUES('backup@example.test','export_admin','Admin','SYS_ADMIN') RETURNING id::text`).Scan(&actor))
	writer := databasebackup.New(f.pool)
	archive, err := writer.Export(ctx)
	require.NoError(t, err)
	defer func() { _ = archive.Close(); _ = os.Remove(archive.Name()) }()
	preview, err := writer.Inspect(ctx, archive, actor)
	require.NoError(t, err)
	restore := func() error {
		_, err := writer.Restore(ctx, archive, actor, preview.SHA256, actor)
		return err
	}
	require.NoError(t, restore())
	job, err := writer.CommittedJob(ctx, actor)
	require.NoError(t, err)
	require.NotNil(t, job)
	_, err = f.pool.Exec(ctx, `INSERT INTO operations.runs(kind,snapshot,scheduled_at) VALUES('monitor','{}',now())`)
	require.NoError(t, err)

	trace := &backupTrace{}
	cfg := f.pool.Config()
	cfg.MaxConns = 1
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	reader := databasebackup.New(pool)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	checkReleased := func() {
		t.Helper()
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, files)
		require.Zero(t, pool.Stat().AcquiredConns())
		require.Eventually(t, func() bool {
			var available bool
			return f.admin.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(728640312)").Scan(&available) == nil && available
		}, 3*time.Second, 10*time.Millisecond)
	}

	trace.beforeBegin = func() { require.ErrorIs(t, restore(), databasebackup.ErrBusy) }
	trace.duringRead = func(context.Context) {
		require.ErrorIs(t, writer.InitializeTasks(ctx, actor, job.ID), databasebackup.ErrBusy)
	}
	file, err := reader.Export(ctx)
	require.NoError(t, err)
	require.Nil(t, trace.beforeBegin)
	require.Nil(t, trace.duringRead)
	// Download is still pending. Initialization can proceed and the file
	// contains the pre-initialization task history.
	require.NoError(t, writer.InitializeTasks(ctx, actor, job.ID))
	require.Len(t, readBackupData(t, file).Tables["operations.runs"], 1)
	require.NoError(t, file.Close())
	require.NoError(t, os.Remove(file.Name()))
	checkReleased()

	for _, timeout := range []bool{false, true} {
		var work context.Context
		var cancel context.CancelFunc
		if timeout {
			work, cancel = context.WithTimeout(ctx, time.Second)
		} else {
			work, cancel = context.WithCancel(ctx)
		}
		trace.duringRead = func(ctx context.Context) {
			if !timeout {
				cancel()
			}
			<-ctx.Done()
		}
		file, err = reader.Export(work)
		cancel()
		require.Nil(t, trace.duringRead)
		require.Nil(t, file)
		require.ErrorIs(t, err, work.Err())
		checkReleased()
	}
	tx, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SELECT directory.backup_restore_begin($1::uuid)", actor)
	require.NoError(t, err)
	file, err = reader.Export(ctx)
	require.Nil(t, file)
	require.ErrorIs(t, err, databasebackup.ErrBusy)
	require.NoError(t, tx.Rollback(ctx))
	checkReleased()

	_, err = f.admin.Exec(ctx, "REVOKE EXECUTE ON FUNCTION directory.backup_table_rows(text) FROM api_runtime")
	require.NoError(t, err)
	file, err = reader.Export(ctx)
	require.Nil(t, file)
	require.Error(t, err)
	checkReleased()
}
