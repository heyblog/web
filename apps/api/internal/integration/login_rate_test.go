//go:build integration

package integration_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/platform/httpapi"
)

func (fixture credentialFixture) loginRequest(ip, identifier, password string) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"identifier":%q,"password":%q}`, identifier, password)
	request := httptest.NewRequest(http.MethodPost, "/api/web/auth/login", strings.NewReader(body))
	request.RemoteAddr = ip + ":1234"
	request.Header.Set(httpapi.WebTokenHeader, credentialAuthToken)
	request.Header.Set(httpapi.RequestIDHeader, "login-test")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	fixture.router.ServeHTTP(response, request)
	return response
}

// Each request uses a fresh IP so the public quota is identical.
func requireLoginFailure(t *testing.T, reference, response *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, response.Code)
	require.JSONEq(t, reference.Body.String(), response.Body.String())
	for _, name := range []string{"RateLimit-Limit", "RateLimit-Remaining", "RateLimit-Reset"} {
		require.NotEmpty(t, reference.Header().Get(name))
		require.Equal(t, reference.Header().Values(name), response.Header().Values(name), name)
	}
	require.Empty(t, response.Header().Values("Retry-After"))
	require.Empty(t, response.Header().Values("Set-Cookie"))
}

func TestLoginAccountRate(t *testing.T) {
	fixture := newCredentialFixture(t)
	require.NoError(t, auth.RegisterRoutes(fixture.router.API, fixture.auth, credentialWebToken, credentialAuthToken))
	_, err := fixture.pool.Exec(t.Context(), `INSERT INTO identity.users(email,username,display_name,password_hash,access_status)
		SELECT 'inactive@example.test','inactive_user','Inactive',password_hash,'SUSPENDED' FROM identity.users WHERE id=$1::uuid`, fixture.actor)
	require.NoError(t, err)

	reference := fixture.loginRequest("192.0.2.1", "missing_user", "wrong-password")
	require.Equal(t, http.StatusUnauthorized, reference.Code)
	require.Contains(t, reference.Body.String(), "invalid_credentials")
	requireLoginFailure(t, reference, fixture.loginRequest("192.0.2.2", "inactive_user", "wrong-password"))

	identifiers := []string{"credential_admin", "credential_admin@example.test"}
	success := fixture.loginRequest("192.0.2.3", identifiers[1], "correct-password")
	require.Equal(t, http.StatusOK, success.Code)
	require.NotEmpty(t, success.Header().Values("Set-Cookie"))
	require.Equal(t, reference.Header().Values("RateLimit-Reset"), success.Header().Values("RateLimit-Reset"))
	for i := range 9 {
		response := fixture.loginRequest(fmt.Sprintf("192.0.2.%d", i+10), identifiers[i%2], "wrong-password")
		requireLoginFailure(t, reference, response)
	}
	requireLoginFailure(t, reference, fixture.loginRequest("192.0.2.30", identifiers[0], "correct-password"))
	requireLoginFailure(t, reference, fixture.loginRequest("192.0.2.31", identifiers[1], "wrong-password"))

	for range 10 {
		response := fixture.loginRequest("192.0.2.40", "missing_user", "wrong-password")
		require.Equal(t, http.StatusUnauthorized, response.Code)
	}
	blocked := fixture.loginRequest("192.0.2.40", "missing_user", "wrong-password")
	require.Equal(t, http.StatusTooManyRequests, blocked.Code)
	require.NotEmpty(t, blocked.Header().Get("Retry-After"))
}
