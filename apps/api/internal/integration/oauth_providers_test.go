//go:build integration

package integration_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/features/sitemanagement"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"
)

func TestOAuthProvidersAndSiteClaims(t *testing.T) {
	fixture := newCredentialFixture(t)
	ctx := t.Context()
	router, err := httpapi.NewRouter(httpapi.Options{
		Mode:   config.ModeDevelopment,
		HTTP:   config.HTTPConfig{MaxBodyBytes: 1 << 20, TrustedProxies: []string{}},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), WebToken: credentialWebToken,
		HealthcheckToken: "oauth-integration-health-token",
	})
	require.NoError(t, err)
	fixture.router = router
	client := &http.Client{Transport: githubRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		body := ""
		switch {
		case request.URL.Query().Get("action") == "token":
			if err := request.ParseForm(); err != nil {
				return nil, err
			}
			code := request.Form.Get("code")
			if code == "version-change" {
				if _, err := fixture.pool.Exec(ctx, `UPDATE identity.users SET auth_version=auth_version+1 WHERE id=$1::uuid`, fixture.actor); err != nil {
					return nil, err
				}
			}
			subject := "42"
			if code == "different-subject" {
				subject = "43"
			}
			body = fmt.Sprintf(`{"status":200,"access_token":%q,"openid":%q}`, code, subject)
		case request.URL.Query().Get("action") == "userinfo":
			verified, blogURL, subject := 1, "https://oauth-blog.example.test/", "42"
			switch request.URL.Query().Get("access_token") {
			case "mismatch":
				blogURL = "https://other.example.test/"
			case "unverified":
				verified = 0
			case "different-subject":
				subject = "43"
			}
			body = fmt.Sprintf(`{"status":200,"data":{"openid":%q,"blog_name":"OAuth Blog","verified":%d,"blog_url":%q,"email":"credential_admin@example.test"}}`, subject, verified, blogURL)
		case request.URL.Path == "/user":
			body = `{"id":42,"login":"oauth-admin","name":"OAuth Admin"}`
		case request.URL.Path == "/user/emails":
			body = `[{"email":"credential_admin@example.test","primary":true,"verified":true}]`
		default:
			body = `{"access_token":"github-token"}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	service := auth.NewService(auth.Dependencies{Pool: fixture.pool, Redis: fixture.redis, OAuthHTTPClient: client, Config: auth.Config{
		AccessSecret: "credential-access-test-secret", RefreshSecret: "credential-refresh-test-secret", AccessTTL: time.Hour, RefreshTTL: time.Hour, WebBaseURL: "https://web.example.test",
		GithubClientID: "github-id", GithubClientSecret: "github-secret", GithubScope: "read:user,user:email", BlogsClubClientID: "blogsclub-id", BlogsClubClientSecret: "blogsclub-secret",
	}})
	claims := sitemanagement.NewService(sitemanagement.NewRepository(fixture.pool), service, publishedProof{})
	service.SetOAuthClaims(claims)
	require.NoError(t, auth.RegisterRoutes(fixture.router.API, service, credentialWebToken, credentialAuthToken))
	request := func() *http.Request {
		r := httptest.NewRequest("GET", "https://web.example.test/", nil)
		r.AddCookie(&http.Cookie{Name: "heyblog_access_token", Value: fixture.access})
		return r
	}
	start := func(provider auth.OAuthProvider, intent, claimID string) auth.OAuthStartResult {
		result, err := service.OAuthStart(ctx, request(), provider, auth.OAuthStartOptions{Mode: "popup", Intent: intent, ClaimID: claimID, Next: "/dashboard/security"})
		require.NoError(t, err)
		return result
	}
	callback := func(provider auth.OAuthProvider, state auth.OAuthStartResult, code string) auth.OAuthResult {
		completion, err := service.OAuthCallback(ctx, request(), provider, code, state.State, state.State, "")
		require.NoError(t, err)
		return completion.Result
	}
	t.Run("login and account operations require their own service credential", func(t *testing.T) {
		for _, tc := range []struct{ credential, intent string }{
			{credentialWebToken, "login"},
			{credentialAuthToken, "bind"},
			{credentialAuthToken, "site-claim"},
			{credentialAuthToken, "email-change"},
		} {
			r := request()
			r.URL, _ = url.Parse("/api/web/auth/github/start?intent=" + tc.intent)
			r.Header.Set(httpapi.WebTokenHeader, tc.credential)
			response := httptest.NewRecorder()
			fixture.router.Auth.ServeHTTP(response, r)
			require.Equal(t, http.StatusForbidden, response.Code, tc.intent)
			require.Empty(t, response.Result().Cookies())
		}
	})
	t.Run("JSON start returns a path-wide HttpOnly cookie", func(t *testing.T) {
		response := httptest.NewRecorder()
		r := request()
		r.URL, _ = url.Parse("/api/web/auth/blogsclub/start?mode=popup")
		r.Header.Set(httpapi.WebTokenHeader, credentialAuthToken)
		r.Header.Set("Accept", "application/json")
		fixture.router.ServeHTTP(response, r)
		require.Equal(t, 200, response.Code, response.Body.String())
		var result auth.OAuthStartResult
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.NotEmpty(t, result.AuthorizationURL)
		require.Regexp(t, `^a_[A-Za-z0-9_-]{32}$`, result.State)
		cookies := response.Result().Cookies()
		require.Len(t, cookies, 1)
		require.Equal(t, "/", cookies[0].Path)
		require.True(t, cookies[0].HttpOnly)
	})
	t.Run("navigation start and JSON login callback preserve all cookies", func(t *testing.T) {
		r := request()
		r.URL, _ = url.Parse("/api/web/auth/github/start?mode=redirect")
		r.Header.Set(httpapi.WebTokenHeader, credentialAuthToken)
		response := httptest.NewRecorder()
		fixture.router.ServeHTTP(response, r)
		require.Equal(t, 302, response.Code, response.Body.String())
		target, err := url.Parse(response.Header().Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "github.com", target.Host)
		require.Equal(t, "https://web.example.test/auth/github/callback", target.Query().Get("redirect_uri"))
		state := start(auth.ProviderBlogsClub, "login", "")
		r = request()
		r.URL, _ = url.Parse("/api/web/auth/blogsclub/callback?code=good&state=" + state.State)
		r.Header.Set(httpapi.WebTokenHeader, credentialAuthToken)
		r.Header.Set("Accept", "application/json")
		r.AddCookie(&http.Cookie{Name: "heyblog_oauth_blogsclub_" + state.State, Value: state.State})
		response = httptest.NewRecorder()
		fixture.router.ServeHTTP(response, r)
		require.Equal(t, 200, response.Code, response.Body.String())
		require.Len(t, response.Result().Cookies(), 3)
		var result auth.OAuthResult
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.Equal(t, "success", result.Outcome)
		require.NotContains(t, response.Body.String(), "heyblog_access_token")
	})
	t.Run("concurrent providers associate the same trusted email", func(t *testing.T) {
		states := []auth.OAuthStartResult{start(auth.ProviderGitHub, "login", ""), start(auth.ProviderBlogsClub, "login", "")}
		providers := []auth.OAuthProvider{auth.ProviderGitHub, auth.ProviderBlogsClub}
		var group sync.WaitGroup
		results := make(chan auth.OAuthResult, 2)
		for i := range providers {
			group.Go(func() {
				completion, err := service.OAuthCallback(ctx, request(), providers[i], "good", states[i].State, states[i].State, "")
				if err != nil {
					t.Error(err)
				}
				results <- completion.Result
			})
		}
		group.Wait()
		close(results)
		for result := range results {
			require.Equal(t, "success", result.Outcome, result.ErrorCode)
		}
		user, err := service.Current(ctx, request())
		require.NoError(t, err)
		require.ElementsMatch(t, []auth.OAuthProvider{auth.ProviderGitHub, auth.ProviderBlogsClub}, user.OAuthProviders)
	})
	t.Run("denial consumes state and clears its cookie", func(t *testing.T) {
		state := start(auth.ProviderBlogsClub, "bind", "")
		require.Regexp(t, `^w_[A-Za-z0-9_-]{32}$`, state.State)
		r := request()
		r.URL, _ = url.Parse("/api/web/auth/blogsclub/callback?error=access_denied&state=" + state.State)
		r.AddCookie(&http.Cookie{Name: "heyblog_oauth_blogsclub_" + state.State, Value: state.State})
		r.Header.Set(httpapi.WebTokenHeader, credentialWebToken)
		r.Header.Set("Accept", "application/json")
		response := httptest.NewRecorder()
		fixture.router.ServeHTTP(response, r)
		require.Equal(t, 200, response.Code, response.Body.String())
		var result auth.OAuthResult
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.Equal(t, "oauth_denied", result.ErrorCode)
		require.Equal(t, "bind", result.Intent)
		cookies := response.Result().Cookies()
		require.Len(t, cookies, 1)
		require.Equal(t, -1, cookies[0].MaxAge)
		require.Equal(t, "/", cookies[0].Path)
		_, err := service.OAuthCallback(ctx, request(), auth.ProviderBlogsClub, "good", state.State, state.State, "")
		require.Error(t, err)
	})
	t.Run("provider and cookie mismatch cannot consume another attempt", func(t *testing.T) {
		state := start(auth.ProviderBlogsClub, "bind", "")
		_, err := service.OAuthCallback(ctx, request(), auth.ProviderGitHub, "good", state.State, state.State, "")
		require.Error(t, err)
		_, err = service.OAuthCallback(ctx, request(), auth.ProviderBlogsClub, "good", state.State, "wrong", "")
		require.Error(t, err)
		require.Equal(t, "success", callback(auth.ProviderBlogsClub, state, "good").Outcome)
	})
	t.Run("site mismatch retains binding and permits fresh retry", func(t *testing.T) {
		_, rotated, err := service.OAuthUnbind(ctx, request(), auth.ProviderBlogsClub)
		require.NoError(t, err)
		fixture.access = rotated[0]
		insertBlogSite(ctx, t, fixture.pool, "OAuth0001", "OAuth Blog", "oauth-blog.example.test")
		actor, err := service.Current(ctx, request())
		require.NoError(t, err)
		created, err := claims.Create(ctx, actor, sitemanagement.SiteClaimCreateInput{ShortID: "OAuth0001", Method: sitemanagement.BlogsClub})
		require.NoError(t, err)
		require.Empty(t, created.Token)
		result := callback(auth.ProviderBlogsClub, start(auth.ProviderBlogsClub, "site-claim", created.Claim.ID), "mismatch")
		require.Equal(t, "blogsclub_site_mismatch", result.ErrorCode)
		bound, err := service.Current(ctx, request())
		require.NoError(t, err)
		require.Contains(t, bound.OAuthProviders, auth.ProviderBlogsClub)
		claim, err := claims.Detail(ctx, actor, created.Claim.ID, false)
		require.NoError(t, err)
		require.Equal(t, "PENDING", claim.Status)
		result = callback(auth.ProviderBlogsClub, start(auth.ProviderBlogsClub, "site-claim", created.Claim.ID), "good")
		require.Equal(t, "success", result.Outcome, result.ErrorCode)
		owner, err := claims.CurrentOwner(ctx, actor, "OAuth0001")
		require.NoError(t, err)
		require.Equal(t, actor.ID, owner.UserID)
	})
	t.Run("a callback cannot bind under a different current account", func(t *testing.T) {
		state := start(auth.ProviderBlogsClub, "bind", "")
		_, err := fixture.pool.Exec(ctx, `INSERT INTO identity.users(email,username,display_name,password_hash,email_verified_at) SELECT 'other-oauth@example.test','oauth_other','Other',password_hash,clock_timestamp() FROM identity.users WHERE id=$1::uuid`, fixture.actor)
		require.NoError(t, err)
		_, tokens, err := service.Login(ctx, "oauth_other", "correct-password", allowLoginAttempt)
		require.NoError(t, err)
		other := httptest.NewRequest("GET", "/", nil)
		other.AddCookie(&http.Cookie{Name: "heyblog_access_token", Value: tokens[0]})
		completion, err := service.OAuthCallback(ctx, other, auth.ProviderBlogsClub, "good", state.State, state.State, "")
		require.NoError(t, err)
		require.Equal(t, "oauth_actor_changed", completion.Result.ErrorCode)
		require.Equal(t, "error", completion.Result.Outcome)
	})
	t.Run("account changes during exchange prevent final identity write", func(t *testing.T) {
		state := start(auth.ProviderBlogsClub, "bind", "")
		result := callback(auth.ProviderBlogsClub, state, "version-change")
		require.Equal(t, "oauth_actor_changed", result.ErrorCode)
	})
	t.Run("bound provider proves identity and the exact site after a local email change", func(t *testing.T) {
		_, err := fixture.pool.Exec(ctx, `UPDATE identity.users SET email='changed-oauth@example.test' WHERE id=$1::uuid`, fixture.actor)
		require.NoError(t, err)
		_, err = fixture.pool.Exec(ctx, `UPDATE identity.users SET email_verified_at=clock_timestamp() WHERE id=$1::uuid`, fixture.actor)
		require.NoError(t, err)
		_, tokens, err := service.Login(ctx, "changed-oauth@example.test", "correct-password", allowLoginAttempt)
		require.NoError(t, err)
		fixture.access = tokens[0]
		status, err := service.StartEmailChange(ctx, request(), "next-oauth@example.test")
		require.NoError(t, err)
		oauth := func(code string) auth.OAuthResult {
			state, err := service.OAuthStart(ctx, request(), auth.ProviderBlogsClub, auth.OAuthStartOptions{
				Mode: "popup", Intent: "email-change", EmailChangeID: status.Request.ID,
			})
			require.NoError(t, err)
			return callback(auth.ProviderBlogsClub, state, code)
		}
		require.Equal(t, "oauth_identity_not_bound", oauth("different-subject").ErrorCode)
		require.Equal(t, "success", oauth("good").Outcome)
		confirmed, err := service.EmailChange(ctx, request())
		require.NoError(t, err)
		require.True(t, confirmed.Request.OldVerified)
		require.False(t, confirmed.Request.NewVerified)

		actor, err := service.Current(ctx, request())
		require.NoError(t, err)
		created, err := claims.Create(ctx, actor, sitemanagement.SiteClaimCreateInput{
			ShortID: "OAuth0001", Method: sitemanagement.BlogsClub, EmailChangeID: status.Request.ID,
		})
		require.NoError(t, err)
		prove := func(code string) auth.OAuthResult {
			return callback(auth.ProviderBlogsClub, start(auth.ProviderBlogsClub, "site-claim", created.Claim.ID), code)
		}
		require.Equal(t, "blogsclub_bind_email_mismatch", prove("different-subject").ErrorCode)
		require.Equal(t, "blogsclub_site_mismatch", prove("mismatch").ErrorCode)
		result := prove("good")
		require.Equal(t, "success", result.Outcome, result.ErrorCode)
		confirmed, err = service.EmailChange(ctx, request())
		require.NoError(t, err)
		require.Len(t, confirmed.Sites, 1)
		require.Equal(t, "verified", confirmed.Sites[0].Status)
	})
}
