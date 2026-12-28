//go:build integration

package integration_test

import (
	"context"
	"os"
	"regexp"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/databasebackup"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestOverwriteInvalidatesImportedCredentialsOnlyOnCommit(t *testing.T) {
	ctx := t.Context()
	f := newCredentialFixture(t)
	svc := databasebackup.New(f.pool)
	_, err := f.pool.Exec(ctx, `INSERT INTO identity.users(email,username,display_name,role,password_hash,email_verified_at)
 SELECT name||'@example.test',name,name,role_name,u.password_hash,now() FROM identity.users u
 CROSS JOIN (VALUES('other_admin','SYS_ADMIN'),('reset_member','USER')) AS extra(name,role_name)
 WHERE u.id=$1`, f.actor)
	require.NoError(t, err)
	const unverified = "verify_member@example.test"
	require.NoError(t, f.auth.Register(ctx, "verify_member", unverified, "unverified-password"))
	code := regexp.MustCompile(`[0-9]{6}`).FindString(f.recorder.messages[len(f.recorder.messages)-1].Text)
	require.NotEmpty(t, code)
	reset := auth.NewService(auth.Dependencies{Pool: f.pool, Redis: f.redis, MailSender: f.recorder, Config: auth.Config{
		RefreshSecret: "credential-refresh-test-secret", PasswordResetTTL: time.Hour, WebBaseURL: "https://web.example.test", MailFrom: "verify@example.test",
	}})
	link := func(name string) string {
		t.Helper()
		outcome, err := reset.ForgotPassword(ctx, name+"@example.test")
		require.NoError(t, err)
		require.Equal(t, auth.PasswordResetSent, outcome)
		match := regexp.MustCompile(`token=([^\s]+)`).FindStringSubmatch(f.recorder.messages[len(f.recorder.messages)-1].Text)
		require.Len(t, match, 2)
		return match[1]
	}
	member := link("reset_member")
	admin, other := link("credential_admin"), link("other_admin")
	_, err = f.pool.Exec(ctx, `INSERT INTO identity.email_verification_codes(user_id,email,code_hash,expires_at)
 SELECT id,email,'retained',now()+interval '1 hour' FROM identity.users WHERE role='SYS_ADMIN';
 INSERT INTO identity.password_reset_tokens(user_id,email,token_hash,created_at,expires_at,consumed_at)
 SELECT id,email,'historical','2020-01-01','2020-01-03','2020-01-02' FROM identity.users WHERE username='reset_member'`)
	require.NoError(t, err)
	file, err := svc.Export(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close(); _ = os.Remove(file.Name()) })
	preview, err := svc.Inspect(ctx, file, f.actor)
	require.NoError(t, err)
	_, err = svc.RestoreWithProgress(ctx, file, f.actor, preview.SHA256, f.actor, databasebackup.RestoreJob{ID: uuid.NewString()}, func(p databasebackup.RestoreProgress) error {
		if p.Stage == "committing" {
			return context.Canceled
		}
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	// Both credentials are consumed after export. Replaying the archive must
	// never make them usable again, even with the original signing secrets.
	require.NoError(t, f.auth.VerifyEmail(ctx, unverified, code))
	require.NoError(t, reset.ResetPassword(ctx, member, "changed-password"))
	for range 2 {
		_, err = svc.Restore(ctx, file, f.actor, preview.SHA256, f.actor)
		require.NoError(t, err)
		var denied *auth.AuthError
		require.ErrorAs(t, reset.ResetPassword(ctx, member, "replayed-password"), &denied)
		require.Equal(t, "invalid_password_reset_token", denied.Code)
		require.ErrorAs(t, f.auth.VerifyEmail(ctx, unverified, code), &denied)
		require.Equal(t, "invalid_verification_code", denied.Code)
		var intact bool
		require.NoError(t, f.pool.QueryRow(ctx, `SELECT
   (SELECT count(*)=2 FROM identity.email_verification_codes WHERE code_hash='retained' AND consumed_at IS NULL)
   AND EXISTS(SELECT FROM identity.password_reset_tokens WHERE token_hash='historical' AND consumed_at='2020-01-02')
   AND EXISTS(SELECT FROM identity.users WHERE email=$1 AND email_verified_at IS NULL)`, unverified).Scan(&intact))
		require.True(t, intact)
	}
	// A reset approved before replacement cannot issue a new link afterwards.
	cfg := f.pool.Config()
	trace := &backupTrace{beforeBegin: func() {
		_, err := svc.Restore(ctx, file, f.actor, preview.SHA256, f.actor)
		require.NoError(t, err)
	}}
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	inflight := auth.NewService(auth.Dependencies{Pool: pool, MailSender: f.recorder, Config: auth.Config{PasswordResetTTL: time.Hour}})
	_, err = inflight.ForgotPassword(ctx, "reset_member@example.test")
	var changed *auth.AuthError
	require.ErrorAs(t, err, &changed)
	require.Equal(t, "account_token_invalid", changed.Code)
	require.Nil(t, trace.beforeBegin)

	require.NoError(t, reset.ResetPassword(ctx, admin, "first-admin-password"))
	require.NoError(t, reset.ResetPassword(ctx, other, "other-admin-password"))
	require.NoError(t, reset.ResetPassword(ctx, link("reset_member"), "fresh-password"))
	require.NoError(t, f.auth.ResendVerification(ctx, unverified))
	fresh := regexp.MustCompile(`[0-9]{6}`).FindString(f.recorder.messages[len(f.recorder.messages)-1].Text)
	require.NoError(t, f.auth.VerifyEmail(ctx, unverified, fresh))
}
