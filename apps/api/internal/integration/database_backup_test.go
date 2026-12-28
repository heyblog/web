//go:build integration

package integration_test

import (
	"errors"
	"heyblog-api/internal/features/apikey"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/siteaudit"
)

func TestDatabaseBackupRestoresOriginalIdentifiers(t *testing.T) {
	source := newAuditMigrationFixture(t)
	if _, err := source.provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	var actor string
	if err := source.pool.QueryRow(t.Context(), `INSERT INTO identity.users(email,username,display_name,role) VALUES('source@example.test','source_admin','Source','SYS_ADMIN') RETURNING id::text`).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	var siteID pgtype.UUID
	if err := source.pool.QueryRow(t.Context(), `WITH parent AS (INSERT INTO site_registry.sites(short_id,normalized_host,revision,blog_status)
 VALUES('Backup123','backup.example.test',9007199254740992,'BLOG') RETURNING id)
 INSERT INTO blog.blogs(id,name,is_ai_operated) SELECT id,'Backup site',true FROM parent RETURNING id`).Scan(&siteID); err != nil {
		t.Fatal(err)
	}
	credential := seedDatabaseBackup(t, source, actor, siteID)
	service := databasebackup.New(source.pool)
	file, err := service.Export(t.Context())
	if err != nil {
		var pgerr *pgconn.PgError
		if errors.As(err, &pgerr) {
			t.Fatalf("export failed: %#v", pgerr)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	target := newAuditMigrationFixture(t)
	if _, err := target.provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	var retained string
	if err := target.pool.QueryRow(t.Context(), `INSERT INTO identity.users(email,username,display_name,role) VALUES('target@example.test','target_admin','Target','SYS_ADMIN') RETURNING id::text`).Scan(&retained); err != nil {
		t.Fatal(err)
	}
	if _, err := target.pool.Exec(t.Context(), `INSERT INTO identity.email_change_requests(user_id,auth_version,old_email,new_email,expires_at)
		SELECT id,auth_version,email,'replacement@example.test',clock_timestamp()+interval '7 days'
		FROM identity.users WHERE id=$1::uuid`, retained); err != nil {
		t.Fatal(err)
	}
	if _, err := target.pool.Exec(t.Context(), `WITH u AS (
 INSERT INTO identity.users(email,username,display_name) VALUES ('prior@example.test','prior_user','Prior') RETURNING id,email
 ), c AS (
 INSERT INTO identity.email_verification_codes(user_id,email,code_hash,expires_at) SELECT id,email,'prior-code',now()+interval '1 hour' FROM u)
 INSERT INTO identity.password_reset_tokens(user_id,email,token_hash,expires_at) SELECT id,email,'prior-reset',now()+interval '1 hour' FROM u`); err != nil {
		t.Fatal(err)
	}
	insertBlogSite(t.Context(), t, target.pool, "PriorSite", "Prior site", "prior.example.test")
	restore := databasebackup.New(target.pool)
	preview, err := restore.Inspect(t.Context(), file, retained)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.CanRestore || preview.SchemaVersion != 16 {
		t.Fatalf("unexpected inspection: %+v", preview)
	}
	verifyBackupRestoreLocks(t, target, retained)
	verifyBackupRestoreRollback(t, target, restore, file, retained, preview.SHA256, actor)
	verifyBackupRestoreCancellation(t, target, restore, file, retained, preview.SHA256, actor)
	result, err := restore.Restore(t.Context(), file, retained, preview.SHA256, preview.SourceAdmins[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.AdminMapping.SourceID != actor || result.AdminMapping.TargetID != retained {
		t.Fatal("administrator mapping mismatch")
	}
	var pendingEmailChanges int
	if err := target.pool.QueryRow(t.Context(), `SELECT count(*) FROM identity.email_change_requests`).Scan(&pendingEmailChanges); err != nil || pendingEmailChanges != 0 {
		t.Fatalf("restore left %d pending email changes: %v", pendingEmailChanges, err)
	}
	var actual string
	if err := target.pool.QueryRow(t.Context(), `SELECT id::text FROM site_registry.sites WHERE short_id='Backup123'`).Scan(&actual); err != nil {
		t.Fatal(err)
	}
	if actual != integrationUUIDText(t, siteID) {
		t.Fatal("business identifier changed")
	}
	reexport, err := restore.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reexport.Close(); _ = os.Remove(reexport.Name()) })
	compareDatabaseBackups(t, file, reexport, actor, retained)
	var auditID, canonicalTagID string
	if err := target.pool.QueryRow(t.Context(), `SELECT a.id::text,t.id::text FROM site_review.site_audits a CROSS JOIN taxonomy.tags t
		WHERE a.lookup_secret_hash=decode(repeat('cd',32),'hex') AND t.name='计算机'`).Scan(&auditID, &canonicalTagID); err != nil {
		t.Fatal(err)
	}
	audits := siteaudit.NewService(siteaudit.Dependencies{Repository: siteaudit.NewRepository(target.pool)})
	detail, err := audits.AuditDetail(t.Context(), auditID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.ProposedSnapshot.Tags) != 1 || detail.ProposedSnapshot.Tags[0].ID != canonicalTagID || detail.ProposedSnapshot.Tags[0].Name != "Historical computer" {
		t.Fatalf("restored historical LABEL did not resolve: %+v", detail.ProposedSnapshot.Tags)
	}
	keys := apikey.NewService(apikey.NewRepository(target.pool), time.Now)
	principal, err := keys.Authenticate(t.Context(), credential.Token, apikey.AccessPolicy{Audiences: []apikey.Audience{apikey.AudienceInternal}, Scope: apikey.ScopeExampleCall})
	if err != nil || principal.KeyID != credential.Key.ID {
		t.Fatalf("restored API credential failed: %v", err)
	}
}
