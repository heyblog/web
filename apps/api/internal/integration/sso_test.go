//go:build integration

package integration_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/platform/httpapi"
)

func TestCrossSiteSession(t *testing.T) {
	f := newCredentialFixture(t)
	require.NoError(t, auth.RegisterRoutes(f.router.API, f.auth, credentialWebToken, credentialAuthToken))
	type body map[string]string
	call := func(path, token string, cookies []*http.Cookie, data body, status int) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(data)
		require.NoError(t, err)
		method := http.MethodPost
		if path == "me" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, "/api/web/auth/"+path, bytes.NewReader(raw))
		req.Header.Set(httpapi.WebTokenHeader, token)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res := httptest.NewRecorder()
		f.router.Auth.ServeHTTP(res, req)
		require.Equal(t, status, res.Code, path)
		return res
	}
	// Upgrade a session created before host-specific audiences existed.
	ctx := t.Context()
	legacy, err := f.redis.Keys(ctx, "heyblog:auth:session:*").Result()
	require.NoError(t, err)
	require.Len(t, legacy, 1)
	raw, err := f.redis.Get(ctx, legacy[0]).Bytes()
	require.NoError(t, err)
	var record map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &record))
	delete(record, "audience")
	delete(record, "family")
	raw, err = json.Marshal(record)
	require.NoError(t, err)
	require.NoError(t, f.redis.Set(ctx, legacy[0], raw, time.Hour).Err())
	original := []*http.Cookie{{Name: "heyblog_access_token", Value: f.access}}
	call("me", credentialAuthToken, original, nil, 401)
	call("me", credentialWebToken, original, nil, 200)
	login := body{"identifier": "credential_admin", "password": "correct-password"}
	call("login", credentialWebToken, nil, login, 401)
	source := call("login", credentialAuthToken, nil, login, 200).Result().Cookies()
	require.Len(t, source, 2)
	call("me", credentialWebToken, source, nil, 401)
	call("me", credentialAuthToken, source, nil, 200)
	verifier := strings.Repeat("v", 43)
	hash := sha256.Sum256([]byte(verifier))
	state := strings.Repeat("s", 32)
	issue := func(token string, cookies []*http.Cookie) body {
		t.Helper()
		res := call("sso/authorize", token, cookies, body{"state": state, "challenge": base64.RawURLEncoding.EncodeToString(hash[:])}, 200)
		var out body
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &out))
		require.Len(t, out["code"], 43)
		return body{"code": out["code"], "state": state, "verifier": verifier}
	}
	for _, field := range []string{"state", "verifier"} {
		invalid := issue(credentialAuthToken, source)
		invalid[field] = strings.Repeat("x", 43)
		call("sso/exchange", credentialWebToken, nil, invalid, 401)
	}
	call("sso/exchange", credentialAuthToken, nil, issue(credentialAuthToken, source), 401)
	expired := issue(credentialAuthToken, source)
	keys, err := f.redis.Keys(t.Context(), "heyblog:auth:sso:*").Result()
	require.NoError(t, err)
	require.Len(t, keys, 1)
	ttl, err := f.redis.TTL(t.Context(), keys[0]).Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
	require.LessOrEqual(t, ttl, time.Minute)
	require.NoError(t, f.redis.Expire(t.Context(), keys[0], 0).Err())
	call("sso/exchange", credentialWebToken, nil, expired, 401)
	code := issue(credentialAuthToken, source)
	target := call("sso/exchange", credentialWebToken, nil, code, 200).Result().Cookies()
	call("sso/exchange", credentialWebToken, nil, code, 401)
	call("me", credentialAuthToken, target, nil, 401)
	call("refresh", credentialAuthToken, target, nil, 401)
	target = call("refresh", credentialWebToken, target, nil, 200).Result().Cookies()
	reverse := issue(credentialWebToken, target)
	linked := call("sso/exchange", credentialAuthToken, nil, reverse, 200).Result().Cookies()
	pending := issue(credentialAuthToken, source)
	call("logout", credentialWebToken, target, nil, 204)
	call("me", credentialAuthToken, linked, nil, 401)
	call("refresh", credentialAuthToken, source, nil, 401)
	call("sso/exchange", credentialWebToken, nil, pending, 401)
	call("me", credentialWebToken, []*http.Cookie{{Name: "heyblog_access_token", Value: f.access}}, nil, 200)
}
