//go:build integration

package integration_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/infrastructure/mail"
	"heyblog-api/internal/platform/httpapi"
)

func TestAccountSecurity(t *testing.T) {
	fixture := newCredentialFixture(t)
	require.NoError(t, auth.RegisterRoutes(fixture.router.API, fixture.auth, credentialWebToken, credentialAuthToken))

	t.Run("only one concurrent refresh can replace a session", func(t *testing.T) {
		ctx := t.Context()
		_, original, err := fixture.auth.Login(ctx, "credential_admin", "correct-password", allowLoginAttempt)
		require.NoError(t, err)
		refresh := func(token string) *httptest.ResponseRecorder {
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/web/auth/refresh", nil)
			request.Header.Set(httpapi.WebTokenHeader, credentialWebToken)
			request.AddCookie(&http.Cookie{Name: "heyblog_refresh_token", Value: token, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			output := httptest.NewRecorder()
			fixture.router.ServeHTTP(output, request)
			return output
		}
		start := make(chan struct{})
		var wait sync.WaitGroup
		responses := make([]*httptest.ResponseRecorder, 8)
		for i := range responses {
			wait.Go(func() {
				<-start
				responses[i] = refresh(original[1])
			})
		}
		close(start)
		wait.Wait()
		var rotated []*http.Cookie
		for _, response := range responses {
			if response.Code == http.StatusUnauthorized {
				require.Empty(t, response.Header().Values("Set-Cookie"))
				require.Contains(t, response.Body.String(), "session_expired")
				continue
			}
			require.Equal(t, http.StatusOK, response.Code)
			require.Nil(t, rotated, "more than one refresh succeeded")
			require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			result := response.Result()
			rotated = result.Cookies()
			require.NoError(t, result.Body.Close())
		}
		require.Len(t, rotated, 2)
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
		for _, cookie := range rotated {
			require.True(t, cookie.HttpOnly && cookie.SameSite == http.SameSiteLaxMode && cookie.MaxAge > 0)
			request.AddCookie(cookie)
		}
		_, err = fixture.auth.CurrentSession(ctx, profileRequest(ctx, t, original))
		require.Error(t, err)
		user, err := fixture.auth.CurrentSession(ctx, request)
		require.NoError(t, err)
		require.Equal(t, fixture.actor, user.ID)
		require.Equal(t, http.StatusUnauthorized, refresh(original[1]).Code)
		require.NoError(t, fixture.auth.Logout(ctx, request))
		_, _, err = fixture.auth.Refresh(ctx, request)
		require.Error(t, err)
		_, err = fixture.auth.CurrentSession(ctx, request)
		require.Error(t, err)
	})

	t.Run("logout still revokes an access-only session", func(t *testing.T) {
		ctx := t.Context()
		_, tokens, err := fixture.auth.Login(ctx, "credential_admin", "correct-password", allowLoginAttempt)
		require.NoError(t, err)
		request := profileRequest(ctx, t, tokens)
		require.NoError(t, fixture.auth.Logout(ctx, request))
		_, err = fixture.auth.CurrentSession(ctx, request)
		require.Error(t, err)
	})

	t.Run("replacement cannot silently revoke another administrator's grants", func(t *testing.T) {
		ctx := t.Context()
		system, err := fixture.auth.Current(ctx, profileRequest(ctx, t, []string{fixture.access}))
		require.NoError(t, err)
		_, err = fixture.auth.UpdateRole(ctx, system, strings.ToUpper(system.ID), auth.RoleUser)
		var self *auth.AuthError
		require.ErrorAs(t, err, &self)
		require.Equal(t, "self_management_forbidden", self.Code)
		admin := func(name string, grants ...auth.Permission) auth.User {
			var id string
			require.NoError(t, fixture.pool.QueryRow(ctx, `
				INSERT INTO identity.users (username, display_name, email, role)
				VALUES ($1, $1, $2, 'ADMIN') RETURNING id::text`, name, name+"@example.test").Scan(&id))
			user, err := fixture.auth.UpdatePermissions(ctx, system, id, grants)
			require.NoError(t, err)
			return user
		}
		manager := admin("manager", auth.PermissionUserManage)
		target := admin("other_admin", auth.PermissionSiteManage)
		manager.Permissions = append(manager.Permissions, auth.PermissionSiteManage)
		_, err = fixture.auth.UpdatePermissions(ctx, manager, target.ID, nil)
		var denied *auth.AuthError
		require.ErrorAs(t, err, &denied)
		require.Equal(t, "permission_scope_exceeded", denied.Code)
		after, err := fixture.auth.ManagedUser(ctx, system, target.ID)
		require.NoError(t, err)
		require.Equal(t, target, after)
		_, err = fixture.auth.UpdatePermissions(ctx, system, target.ID, nil)
		require.NoError(t, err)
	})

	t.Run("OAuth verifies the mailbox without adopting unverified credentials", func(t *testing.T) {
		ctx := t.Context()
		recorder := &authMailRecorder{}
		client := &http.Client{Transport: githubRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			body := `{"access_token":"fixture"}`
			switch request.URL.Path {
			case "/user":
				body = `{"id":4242,"login":"owner","name":"Owner"}`
			case "/user/emails":
				body = `[{"email":"owner@example.test","primary":true,"verified":true}]`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		// #nosec G101 -- Fixed credentials used only in isolated containers with a fake provider.
		service := auth.NewService(auth.Dependencies{Pool: fixture.pool, Redis: fixture.redis, OAuthHTTPClient: client, MailSender: recorder,
			VerificationMailer: mail.NewVerificationMailer(recorder, "verify@example.test", 10*time.Minute),
			Config: auth.Config{
				AccessSecret: "credential-access-test-secret", RefreshSecret: "credential-refresh-test-secret", AccessTTL: time.Hour, RefreshTTL: time.Hour,
				GithubClientID: "github-id", GithubClientSecret: "github-secret", WebBaseURL: "https://web.example.test", MailFrom: "verify@example.test",
				VerificationTTL: 10 * time.Minute, PasswordResetTTL: 30 * time.Minute,
			}})
		const email = "owner@example.test"
		require.NoError(t, service.Register(ctx, "prior_signup", email, "unverified-password"))
		code := regexp.MustCompile(`[0-9]{6}`).FindString(recorder.messages[0].Text)
		require.NotEmpty(t, code)
		system, err := service.Current(ctx, profileRequest(ctx, t, []string{fixture.access}))
		require.NoError(t, err)
		page, err := service.ManagedUsers(ctx, system, auth.ManagedUsersFilter{Search: "prior_signup"})
		require.NoError(t, err)
		require.Len(t, page.Users, 1)
		prior := page.Users[0]
		sent, err := service.ManagedAction(ctx, system, prior.ID, auth.ManagedRevision{UpdatedAt: prior.UpdatedAt}, "password-reset")
		require.NoError(t, err)
		require.True(t, sent.MailSent)
		reset := regexp.MustCompile(`token=([^\s]+)`).FindStringSubmatch(recorder.messages[1].Text)
		require.Len(t, reset, 2)
		login := func() auth.User {
			start, err := service.OAuthStart(ctx, nil, auth.ProviderGitHub, auth.OAuthStartOptions{})
			require.NoError(t, err)
			result, err := service.OAuthCallback(ctx, nil, auth.ProviderGitHub, "code", start.State, start.State, "")
			require.NoError(t, err)
			require.Equal(t, "success", result.Result.Outcome)
			user, err := service.CurrentSession(ctx, profileRequest(ctx, t, result.Cookies))
			require.NoError(t, err)
			return user
		}
		user := login()
		require.Equal(t, prior.ID, user.ID)
		require.True(t, user.EmailVerified)
		require.False(t, user.HasPassword)
		require.Greater(t, user.AuthVersion, prior.AuthVersion)
		require.Error(t, service.VerifyEmail(ctx, email, code))
		require.Error(t, service.ResetPassword(ctx, reset[1], "another-password"))
		_, _, err = service.Login(ctx, email, "unverified-password", allowLoginAttempt)
		require.Error(t, err)
		_, err = service.ForgotPassword(ctx, email)
		require.NoError(t, err)
		newReset := regexp.MustCompile(`token=([^\s]+)`).FindStringSubmatch(recorder.messages[2].Text)
		require.Len(t, newReset, 2)
		require.NoError(t, service.ResetPassword(ctx, newReset[1], "verified-password"))
		require.True(t, login().HasPassword)
		_, _, err = service.Login(ctx, email, "verified-password", allowLoginAttempt)
		require.NoError(t, err)
	})
}
