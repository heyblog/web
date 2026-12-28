//go:build integration

package integration_test

import (
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/sitemanagement"
)

func TestDatabaseBackupAdministratorChoices(t *testing.T) {
	ctx := t.Context()
	source, target := newAuditMigrationFixture(t), newAuditMigrationFixture(t)
	for _, f := range []auditMigrationFixture{source, target} {
		_, err := f.provider.Up(ctx)
		require.NoError(t, err)
	}
	admin := func(f auditMigrationFixture, id, name, subject string) {
		_, err := f.pool.Exec(ctx, `WITH u AS (
            INSERT INTO identity.users(id,email,username,display_name,role)
            VALUES($1,$2::text||'@example.test',$2,$2,'SYS_ADMIN') RETURNING id)
            INSERT INTO identity.oauth_identities(user_id,provider,provider_user_id) SELECT id,'GITHUB',$3 FROM u`, id, name, subject)
		require.NoError(t, err)
	}
	chosen, other, actor, shared := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	admin(source, chosen, "conflict", "same-subject")
	admin(source, other, "source_other", "other-subject")
	admin(source, shared, "old_name", "old-subject")
	admin(target, actor, "conflict", "same-subject")
	admin(target, shared, "current_name", "current-subject")
	_, err := source.pool.Exec(ctx, `INSERT INTO identity.user_management_permissions(user_id,permission_key,granted_by)
        VALUES($1,'site.manage',$2)`, other, chosen)
	require.NoError(t, err)
	_, err = target.admin.Exec(ctx, `INSERT INTO operations.database_backup_state(last_verified_at) VALUES('2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	_, err = target.pool.Exec(ctx, `INSERT INTO identity.users(email,username,display_name)
        VALUES('previous@example.test','previous','Previous')`)
	require.NoError(t, err)
	file, err := databasebackup.New(source.pool).Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	svc := databasebackup.New(target.pool)
	preview, err := svc.Inspect(ctx, file, actor)
	require.NoError(t, err)
	require.Equal(t, 2, preview.Version)
	require.Equal(t, 2, preview.TargetAdmins)
	require.Len(t, preview.SourceAdmins, 3)
	require.True(t, preview.CanRestore)
	for _, account := range preview.SourceAdmins {
		if account.ID == chosen {
			require.Empty(t, account.Issues)
		} else {
			require.ElementsMatch(t, []databasebackup.Issue{{Code: "admin_username_conflict"}, {Code: "admin_email_conflict"}, {Code: "admin_oauth_conflict"}}, account.Issues)
		}
	}
	before := databaseBackupSnapshot(t, target)
	for _, id := range []string{other, uuid.NewString(), ""} {
		_, err = svc.Restore(ctx, file, actor, preview.SHA256, id)
		require.ErrorIs(t, err, databasebackup.ErrTarget)
	}
	assertDatabaseBackupSnapshot(t, target, before)
	_, err = svc.Restore(ctx, file, actor, preview.SHA256, chosen)
	require.NoError(t, err)
	var valid bool
	require.NoError(t, target.pool.QueryRow(ctx, `SELECT
        (SELECT count(*)=3 AND bool_and(role='SYS_ADMIN') FROM identity.users)
        AND (SELECT count(*)=3 FROM identity.oauth_identities)
        AND EXISTS(SELECT FROM identity.oauth_identities WHERE user_id=$1 AND provider_user_id='same-subject')
        AND EXISTS(SELECT FROM identity.oauth_identities WHERE user_id=$2 AND provider_user_id='other-subject')
        AND EXISTS(SELECT FROM identity.oauth_identities o JOIN identity.users u ON u.id=o.user_id
            WHERE u.id=$3 AND u.username='current_name' AND o.provider_user_id='current-subject')
        AND EXISTS(SELECT FROM identity.user_management_permissions WHERE user_id=$2 AND granted_by=$1 AND permission_key='site.manage')
        AND EXISTS(SELECT FROM operations.database_backup_state WHERE last_verified_at='2026-01-01T00:00:00Z')`, actor, other, shared).Scan(&valid))
	require.True(t, valid)
}

func TestDatabaseBackupClaimReviewMapping(t *testing.T) {
	ctx := t.Context()
	f := newAuditMigrationFixture(t)
	_, err := f.provider.Up(ctx)
	require.NoError(t, err)
	admin := func(name string) auth.User {
		t.Helper()
		user := auth.User{Role: auth.RoleSysAdmin}
		require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO identity.users(email,username,display_name,role)
			VALUES($1::text||'@example.test',$1,$1,'SYS_ADMIN') RETURNING id::text,auth_version`, name).Scan(&user.ID, &user.AuthVersion))
		return user
	}
	applicant, reviewer, other := admin("applicant"), admin("reviewer"), admin("other")
	insertBlogSite(ctx, t, f.pool, "ClaimMap1", "Historical review", "claimmap.example.test")
	claims := sitemanagement.NewService(sitemanagement.NewRepository(f.pool), nil, nil)
	created, err := claims.Create(ctx, applicant, manualRestoreClaim("ClaimMap1"))
	require.NoError(t, err)
	_, err = claims.Review(ctx, reviewer, created.Claim.ID, sitemanagement.SiteClaimReviewInput{Approve: true, Reason: "Evidence verified"})
	require.NoError(t, err)
	svc := databasebackup.New(f.pool)
	file, err := svc.Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	before := databaseBackupSnapshot(t, f)
	// Either direction of the mapping would merge the two sides of this review.
	for actor, blocked := range map[string]string{applicant.ID: reviewer.ID, reviewer.ID: applicant.ID} {
		preview, err := svc.Inspect(ctx, file, actor)
		require.NoError(t, err)
		require.True(t, preview.CanRestore)
		require.Len(t, preview.SourceAdmins, 3)
		for _, account := range preview.SourceAdmins {
			if account.ID == blocked {
				require.Equal(t, []databasebackup.Issue{{Code: "admin_claim_self_review_conflict"}}, account.Issues)
			} else {
				require.Empty(t, account.Issues)
			}
		}
		_, err = svc.Restore(ctx, file, actor, preview.SHA256, blocked)
		require.ErrorIs(t, err, databasebackup.ErrTarget)
		assertDatabaseBackupSnapshot(t, f, before)
	}
	// A different mapping leaves the original decision and ownership intact.
	preview, err := svc.Inspect(ctx, file, reviewer.ID)
	require.NoError(t, err)
	_, err = svc.Restore(ctx, file, reviewer.ID, preview.SHA256, other.ID)
	require.NoError(t, err)
	var intact bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT EXISTS(
		SELECT FROM site_relations.site_claims c JOIN site_relations.site_ownerships o ON o.site_id=c.site_id
		WHERE c.id=$1 AND c.user_id=$2 AND o.user_id=$2 AND c.reviewed_by=$3
		AND c.status='VERIFIED' AND c.review_reason='Evidence verified')`, created.Claim.ID, applicant.ID, reviewer.ID).Scan(&intact))
	require.True(t, intact)
}

func manualRestoreClaim(shortID string) sitemanagement.SiteClaimCreateInput {
	return sitemanagement.SiteClaimCreateInput{ShortID: shortID, Method: sitemanagement.Manual,
		Evidence: "Author ownership statement", EvidenceURL: "https://example.test/about"}
}
