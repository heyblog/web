//go:build integration

package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/taskcenter"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"github.com/stretchr/testify/require"
)

func TestRestoreRejectsStaleEdgeAndSigningReceipts(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.Up(ctx)
	require.NoError(t, err)
	var actor string
	require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
 VALUES('receipts@example.test','receipt_admin','Admin','SYS_ADMIN') RETURNING id::text`).Scan(&actor))
	repo := taskcenter.NewRepository(f.pool, time.Now).WithRuntime(make([]byte, 32), true)
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	require.NoError(t, err)
	taskcenter.RegisterRoutes(router.API, taskcenter.Routes{Repository: repo, WebToken: "web-token", Auth: taskRouteActor{auth.User{ID: actor, Role: auth.RoleSysAdmin}}})
	generate := func(platform string) string {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/web/management/tasks/edge/"+platform+"/generate", strings.NewReader(`{"revision":1}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpapi.WebTokenHeader, "web-token")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, 200, res.Code)
		var connection taskcenter.EdgeConnection
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &connection))
		require.NotNil(t, connection.Pending)
		return connection.Pending.JWK.KeyID
	}
	old := map[string]string{"CF": generate("CF"), "EO": generate("EO")}
	_, err = f.pool.Exec(ctx, `INSERT INTO operations.task_idempotency(scope,key,digest,result)
 VALUES($1::text||':signing:generate','previous-signing-key','digest','{}'),($1::text||':run','keep','digest','{}')`, actor)
	require.NoError(t, err)
	svc := databasebackup.New(f.pool)
	exported, err := svc.Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = exported.Close(); _ = os.Remove(exported.Name()) })
	var archive legacyBudgetTransfer
	dec := json.NewDecoder(exported)
	dec.UseNumber()
	require.NoError(t, dec.Decode(&archive))
	const receipts = "operations.task_idempotency"
	require.Len(t, archive.Tables[receipts], 1)
	require.Equal(t, "keep", archive.Tables[receipts][0]["key"])
	// Reproduce the original v2 inventory with its checksums, including old responses.
	rows, err := f.admin.Query(ctx, `SELECT to_jsonb(t) FROM operations.task_idempotency t`)
	require.NoError(t, err)
	archive.Tables[receipts] = deployedBackupRows(t, rows)
	require.Len(t, archive.Tables[receipts], 4)
	file := archive.file(t)
	original, err := os.ReadFile(file.Name())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file.Name(), bytes.Replace(original, []byte("previous-signing-key"), []byte("tampered-signing-key"), 1), 0600))
	_, err = svc.Inspect(ctx, file, actor)
	require.ErrorIs(t, err, databasebackup.ErrInvalid)
	require.NoError(t, os.WriteFile(file.Name(), original, 0600))
	preview, err := svc.Inspect(ctx, file, actor)
	require.NoError(t, err)
	_, err = svc.Restore(ctx, file, actor, preview.SHA256, actor)
	require.NoError(t, err)
	var kept bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(key='keep') FROM operations.task_idempotency`).Scan(&kept))
	require.True(t, kept)
	for platform, prior := range old {
		key := generate(platform)
		require.NotEqual(t, prior, key)
		var pending string
		require.NoError(t, f.pool.QueryRow(ctx, `SELECT pending_key_id::text FROM operations.edge_connections WHERE platform=$1`, platform).Scan(&pending))
		require.Equal(t, key, pending)
	}
}
