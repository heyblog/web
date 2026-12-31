//go:build integration

package integration_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/auth"
)

func TestOAuthClaimOfUnverifiedAccountClearsPresetPassword(t *testing.T) {
	fixture := newCredentialFixture(t)
	ctx := t.Context()
	// Both accounts share the fixture password hash ("correct-password").
	// The victim account was registered with someone else's email and never
	// verified; the verified account proved mailbox ownership itself.
	_, err := fixture.pool.Exec(ctx, `INSERT INTO identity.users(email,username,display_name,password_hash) SELECT 'victim@example.test','oauth_victim','Victim',password_hash FROM identity.users WHERE id=$1::uuid`, fixture.actor)
	require.NoError(t, err)
	_, err = fixture.pool.Exec(ctx, `INSERT INTO identity.users(email,username,display_name,password_hash,email_verified_at) SELECT 'verified@example.test','oauth_verified','Verified',password_hash,clock_timestamp() FROM identity.users WHERE id=$1::uuid`, fixture.actor)
	require.NoError(t, err)

	identity := map[string]struct{ subject, email string }{
		"victim-token":   {"99", "victim@example.test"},
		"verified-token": {"100", "verified@example.test"},
	}
	client := &http.Client{Transport: githubRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		body := ""
		switch request.URL.Path {
		case "/login/oauth/access_token":
			require.NoError(t, request.ParseForm())
			body = fmt.Sprintf(`{"access_token":%q}`, request.Form.Get("code"))
		case "/user":
			token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
			body = fmt.Sprintf(`{"id":%s,"login":"oauth-user","name":"OAuth User"}`, identity[token].subject)
		case "/user/emails":
			token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
			body = fmt.Sprintf(`[{"email":%q,"primary":true,"verified":true}]`, identity[token].email)
		default:
			return nil, fmt.Errorf("unexpected request %s", request.URL)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	service := auth.NewService(auth.Dependencies{Pool: fixture.pool, Redis: fixture.redis, OAuthHTTPClient: client, Config: auth.Config{
		AccessSecret: "credential-access-test-secret", RefreshSecret: "credential-refresh-test-secret", AccessTTL: time.Hour, RefreshTTL: time.Hour, WebBaseURL: "https://web.example.test",
		GithubClientID: "github-id", GithubClientSecret: "github-secret", GithubScope: "read:user,user:email",
	}})
	login := func(code string) auth.OAuthResult {
		request := httptest.NewRequest("GET", "https://web.example.test/", nil)
		state, err := service.OAuthStart(ctx, request, auth.ProviderGitHub, auth.OAuthStartOptions{Mode: "popup", Intent: "login", Next: "/dashboard/security"})
		require.NoError(t, err)
		completion, err := service.OAuthCallback(ctx, request, auth.ProviderGitHub, code, state.State, state.State, "")
		require.NoError(t, err)
		return completion.Result
	}
	accountState := func(email string) (passwordSet, verified bool, authVersion int) {
		require.NoError(t, fixture.pool.QueryRow(ctx,
			`SELECT password_hash IS NOT NULL, email_verified_at IS NOT NULL, auth_version FROM identity.users WHERE email=$1`, email).
			Scan(&passwordSet, &verified, &authVersion))
		return passwordSet, verified, authVersion
	}

	_, _, victimVersion := accountState("victim@example.test")
	require.Equal(t, "success", login("victim-token").Outcome)
	passwordSet, verified, claimedVersion := accountState("victim@example.test")
	require.False(t, passwordSet, "preset password must be cleared when an unverified account is claimed")
	require.True(t, verified)
	require.Greater(t, claimedVersion, victimVersion)
	_, _, err = service.Login(ctx, "victim@example.test", "correct-password", allowLoginAttempt)
	require.Error(t, err, "preset password must not log in after the claim")
	require.NoError(t, auth.RegisterRoutes(fixture.router.API, service, credentialWebToken, credentialAuthToken))
	requireLoginFailure(t, fixture.loginRequest("192.0.2.1", "missing_user", "wrong-password"),
		fixture.loginRequest("192.0.2.2", "victim@example.test", "correct-password"))

	_, _, verifiedVersion := accountState("verified@example.test")
	require.Equal(t, "success", login("verified-token").Outcome)
	passwordSet, verified, associatedVersion := accountState("verified@example.test")
	require.True(t, passwordSet, "verified account keeps its password")
	require.True(t, verified)
	require.Equal(t, verifiedVersion, associatedVersion)
	_, _, err = service.Login(ctx, "verified@example.test", "correct-password", allowLoginAttempt)
	require.NoError(t, err)
}
