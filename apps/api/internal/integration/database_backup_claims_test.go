//go:build integration

package integration_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/sitemanagement"
)

func TestOverwriteRejectsStaleSiteClaimWrites(t *testing.T) {
	ctx := t.Context()
	f := newCredentialFixture(t)
	_, err := f.pool.Exec(ctx, `WITH accounts AS (
		INSERT INTO identity.users(email,username,display_name,role,password_hash,email_verified_at)
		SELECT name||'@example.test',name,name,role_name,u.password_hash,now() FROM identity.users u
		CROSS JOIN (VALUES('reviewer','ADMIN'),('applicant','USER')) AS extra(name,role_name)
		WHERE u.id=$1 RETURNING id,role)
		INSERT INTO identity.user_management_permissions(user_id,permission_key,granted_by)
		SELECT id,'site_audit.review',$1 FROM accounts WHERE role='ADMIN'`, f.actor)
	require.NoError(t, err)
	login := func(name string) auth.User {
		t.Helper()
		user, _, err := f.auth.Login(ctx, name, "correct-password", allowLoginAttempt)
		require.NoError(t, err)
		return user
	}
	applicant, reviewer := login("applicant"), login("reviewer")
	store := sitemanagement.NewRepository(f.pool)
	claims := sitemanagement.NewService(store, f.auth, claimsProofVerifier{})
	insertBlogSite(ctx, t, f.pool, "Pending01", "Pending review", "pending.example.test")
	insertBlogSite(ctx, t, f.pool, "Owned0001", "Verified ownership", "owned.example.test")
	manual, err := claims.Create(ctx, applicant, manualRestoreClaim("Pending01"))
	require.NoError(t, err)
	dns, err := claims.Create(ctx, applicant, sitemanagement.SiteClaimCreateInput{ShortID: "Pending01", Method: sitemanagement.DNS})
	require.NoError(t, err)
	approved, err := claims.Create(ctx, applicant, manualRestoreClaim("Owned0001"))
	require.NoError(t, err)
	approve := sitemanagement.SiteClaimReviewInput{Approve: true, Reason: "Evidence reviewed"}
	reject := sitemanagement.SiteClaimReviewInput{Reason: "Insufficient evidence"}
	_, err = claims.Review(ctx, reviewer, approved.Claim.ID, approve)
	require.NoError(t, err)
	owner, err := claims.CurrentOwner(ctx, applicant, "Owned0001")
	require.NoError(t, err)
	revoke := sitemanagement.OwnershipInput{OwnershipID: owner.ID, Revision: owner.Revision,
		Reason: "Ownership revoked", Evidence: "Independent revocation evidence"}

	// Restore the same account IDs, passwords and auth versions. Only the session generation changes.
	svc := databasebackup.New(f.pool)
	file, err := svc.Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	preview, err := svc.Inspect(ctx, file, f.actor)
	require.NoError(t, err)
	_, err = svc.Restore(ctx, file, f.actor, preview.SHA256, f.actor)
	require.NoError(t, err)
	original, err := store.Claim(ctx, dns.Claim.ID)
	require.NoError(t, err)
	unauthorized := func(err error) {
		t.Helper()
		var denied *auth.AuthError
		require.ErrorAs(t, err, &denied)
		require.Equal(t, 401, denied.StatusCode)
	}
	create := sitemanagement.SiteClaimCreateInput{ShortID: "Pending01", Method: sitemanagement.File}
	_, err = claims.Create(ctx, applicant, create)
	unauthorized(err)
	_, err = claims.Cancel(ctx, applicant, dns.Claim.ID)
	unauthorized(err)
	_, err = claims.Regenerate(ctx, applicant, dns.Claim.ID)
	unauthorized(err)
	for _, decision := range []sitemanagement.SiteClaimReviewInput{approve, reject} {
		_, err = claims.Review(ctx, reviewer, manual.Claim.ID, decision)
		unauthorized(err)
	}
	unauthorized(claims.Revoke(ctx, reviewer, "Owned0001", revoke))
	unchanged, err := store.Claim(ctx, dns.Claim.ID)
	require.NoError(t, err)
	require.Equal(t, original, unchanged)
	var count int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM site_relations.site_claims`).Scan(&count))
	require.Equal(t, 3, count)

	// Fresh logins work. Removing review permission alone must also fence an in-flight request.
	fresh, current := login("applicant"), login("reviewer")
	require.Equal(t, applicant.AuthVersion, fresh.AuthVersion)
	require.Equal(t, reviewer.AuthVersion, current.AuthVersion)
	_, err = claims.Create(ctx, fresh, create)
	require.NoError(t, err)
	_, err = claims.Regenerate(ctx, fresh, dns.Claim.ID)
	require.NoError(t, err)
	_, err = claims.Cancel(ctx, fresh, dns.Claim.ID)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `DELETE FROM identity.user_management_permissions WHERE user_id=$1`, current.ID)
	require.NoError(t, err)
	forbidden := func(err error) {
		t.Helper()
		var denied *sitemanagement.ServiceError
		require.ErrorAs(t, err, &denied)
		require.Equal(t, 403, denied.Status)
		require.Equal(t, "forbidden", denied.Code)
	}
	for _, decision := range []sitemanagement.SiteClaimReviewInput{approve, reject} {
		_, err = claims.Review(ctx, current, manual.Claim.ID, decision)
		forbidden(err)
	}
	forbidden(claims.Revoke(ctx, current, "Owned0001", revoke))
	_, err = f.pool.Exec(ctx, `INSERT INTO identity.user_management_permissions(user_id,permission_key,granted_by)
		VALUES($1,'site_audit.review',$2)`, current.ID, f.actor)
	require.NoError(t, err)
	_, err = claims.Review(ctx, current, manual.Claim.ID, approve)
	require.NoError(t, err)
	require.NoError(t, claims.Revoke(ctx, current, "Owned0001", revoke))
}
