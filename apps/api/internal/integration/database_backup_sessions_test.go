//go:build integration

package integration_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/databasebackup"
	"heyblog-api/internal/features/sitemanagement"
	"heyblog-api/internal/platform/apperror"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOverwriteInvalidatesImportedSessionsOnlyOnCommit(t *testing.T) {
	ctx := t.Context()
	f := newCredentialFixture(t)
	svc := databasebackup.New(f.pool)
	login := func(name string) *http.Request {
		t.Helper()
		_, tokens, err := f.auth.Login(ctx, name, "correct-password", allowLoginAttempt)
		require.NoError(t, err)
		for _, token := range tokens {
			payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
			require.NoError(t, err)
			require.NotContains(t, string(payload), "session_version")
		}
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(&http.Cookie{Name: "heyblog_access_token", Value: tokens[0]})
		req.AddCookie(&http.Cookie{Name: "heyblog_refresh_token", Value: tokens[1]})
		return req
	}
	_, err := f.pool.Exec(ctx, `INSERT INTO identity.users(email,username,display_name,role,password_hash,email_verified_at)
 SELECT name||'@example.test',name,name,role_name,u.password_hash,now() FROM identity.users u
 CROSS JOIN (VALUES('second_admin','SYS_ADMIN'),('member','USER')) AS extra(name,role_name)
 WHERE u.id=$1`, f.actor)
	require.NoError(t, err)
	admin, other, member := login("credential_admin"), login("second_admin"), login("member")
	second, err := f.auth.Current(ctx, other)
	require.NoError(t, err)
	require.Error(t, svc.InitializeTasks(ctx, f.actor, uuid.NewString()))
	applicant, err := f.auth.Current(ctx, member)
	require.NoError(t, err)
	insertBlogSite(ctx, t, f.pool, "Claim1234", "Claim", "claim.example.test")
	_, err = f.pool.Exec(ctx, `INSERT INTO identity.oauth_identities(user_id,provider,provider_user_id) VALUES($1,'BLOGSCLUB','42')`, applicant.ID)
	require.NoError(t, err)
	claims := sitemanagement.NewService(sitemanagement.NewRepository(f.pool), f.auth, nil)
	created, err := claims.Create(ctx, applicant, sitemanagement.SiteClaimCreateInput{ShortID: "Claim1234", Method: sitemanagement.BlogsClub})
	require.NoError(t, err)
	proof := auth.OAuthSiteProof{Subject: "42", BlogURL: created.Claim.Address, Verified: true}
	insertBlogSite(ctx, t, f.pool, "DnsTest01", "DNS claim", "dns-claim.example.test")
	dns, err := claims.Create(ctx, applicant, sitemanagement.SiteClaimCreateInput{ShortID: "DnsTest01", Method: sitemanagement.DNS})
	require.NoError(t, err)
	file, err := svc.Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	preview, err := svc.Inspect(ctx, file, f.actor)
	require.NoError(t, err)
	require.True(t, preview.CanRestore)
	_, err = svc.RestoreWithProgress(ctx, file, f.actor, preview.SHA256, f.actor, databasebackup.RestoreJob{ID: uuid.NewString()}, func(p databasebackup.RestoreProgress) error {
		if p.Stage == "committing" {
			return context.Canceled
		}
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	_, err = f.auth.Current(ctx, member)
	require.NoError(t, err)
	latest, err := svc.CommittedJob(ctx, f.actor)
	require.NoError(t, err)
	require.Nil(t, latest)
	// Replace the exact same UUID, password and auth_version twice.
	var stale []*http.Request
	for range 2 {
		applicant, err = f.auth.Current(ctx, member)
		require.NoError(t, err)
		require.NoError(t, claims.ValidateOAuthClaim(ctx, applicant, created.Claim.ID))
		verifier := waitingClaimVerifier{entered: make(chan struct{}), release: make(chan struct{})}
		checking := sitemanagement.NewService(sitemanagement.NewRepository(f.pool), f.auth, verifier)
		finished := make(chan error, 1)
		go func(actor auth.User) {
			_, err := checking.Check(ctx, actor, dns.Claim.ID)
			finished <- err
		}(applicant)
		select {
		case <-verifier.entered:
		case err := <-finished:
			t.Fatalf("DNS verification did not start: %v", err)
		}
		stale = append(stale, member)
		_, err = svc.Restore(ctx, file, f.actor, preview.SHA256, f.actor)
		require.NoError(t, err)
		close(verifier.release)
		var staleDNS *auth.AuthError
		require.ErrorAs(t, <-finished, &staleDNS)
		require.Equal(t, 401, staleDNS.StatusCode)
		if latest != nil {
			require.Error(t, svc.InitializeTasks(ctx, f.actor, latest.ID))
		}
		latest, err = svc.CommittedJob(ctx, f.actor)
		require.NoError(t, err)
		require.NotNil(t, latest)
		require.Error(t, svc.InitializeTasks(ctx, second.ID, latest.ID))
		invisible, err := svc.CommittedJob(ctx, second.ID)
		require.NoError(t, err)
		require.Nil(t, invisible)
		for _, req := range stale {
			var denied *auth.AuthError
			_, err = f.auth.Current(ctx, req)
			require.ErrorAs(t, err, &denied)
			require.Equal(t, 401, denied.StatusCode)
			_, _, err = f.auth.Refresh(ctx, req)
			require.ErrorAs(t, err, &denied)
			require.Equal(t, 401, denied.StatusCode)
		}
		var conflict *apperror.Error
		err = claims.CompleteOAuthClaim(ctx, applicant, created.Claim.ID, proof)
		require.ErrorAs(t, err, &conflict)
		require.Equal(t, apperror.KindConflict, conflict.Kind())
		require.Equal(t, "oauth_actor_changed", conflict.Code())
		member = login("member@example.test")
		for _, req := range []*http.Request{member, admin, other} {
			_, err = f.auth.Current(ctx, req)
			require.NoError(t, err)
		}
	}
	fresh, err := f.auth.Current(ctx, member)
	require.NoError(t, err)
	body, err := json.Marshal(fresh)
	require.NoError(t, err)
	require.NotContains(t, string(body), "session_version")
	require.NoError(t, claims.CompleteOAuthClaim(ctx, fresh, created.Claim.ID, proof))

	for _, req := range []*http.Request{member, admin, other} {
		_, _, err = f.auth.Refresh(ctx, req)
		require.NoError(t, err)
	}

	// An in-flight password check cannot start a session for the replacement account.
	replaced := false
	_, tokens, err := f.auth.Login(ctx, "member", "correct-password", func(string) error {
		_, restoreErr := svc.Restore(ctx, file, f.actor, preview.SHA256, f.actor)
		require.NoError(t, restoreErr)
		replaced = true
		return nil
	})
	require.True(t, replaced)
	require.Empty(t, tokens)
	var denied *auth.AuthError
	require.ErrorAs(t, err, &denied)
	require.Equal(t, 401, denied.StatusCode)
}
