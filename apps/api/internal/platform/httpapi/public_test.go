package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

func TestPublicRegistrationSharesOnlyExplicitMethods(t *testing.T) {
	t.Parallel()
	cfg := testHTTPConfig()
	const origin = "https://web.example.test"
	cfg.CORS.AllowOrigins = []string{origin}
	router := newRouterWithConfig(t, cfg, nil, io.Discard)
	type input struct {
		ID string `path:"id"`
	}
	type output struct {
		Body string
	}
	handler := func(ctx context.Context, in *input) (*output, error) {
		if Request(ctx) == nil {
			t.Fatal("missing request context")
		}
		return &output{Body: in.ID}, nil
	}
	op := huma.Operation{
		Path: "/api/internal/v1/items/{id}", Method: http.MethodGet, OperationID: "get-item",
		Middlewares: huma.Middlewares{HumaBearerAuthorization("valid", "test")},
		Metadata:    map[string]any{"test": true},
	}
	RegisterInternal(router.API, op, handler)
	op.Method, op.OperationID = http.MethodPost, "update-item"
	RegisterAuth(router.API, op, handler)

	const path = "/api/internal/v1/items/42"
	for _, tc := range []struct {
		handler            http.Handler
		method, path, auth string
		status             int
	}{
		{router, "GET", path, "valid", 200},
		{router.Auth, "POST", path, "valid", 200},
		{router.Auth, "GET", path, "valid", 405},
		{router.Web, "GET", path, "valid", 404},
		{router.External, "GET", path, "valid", 404},
		{router.Internal, "GET", path, "valid", 200},
		{router, "POST", path, "valid", 200},
		{router.Internal.Ingress, "GET", path, "valid", 200},
		{router.Internal.Ingress, "GET", path, "invalid", 401},
		{router.Internal.Ingress, "POST", path, "valid", 405},
		{router.Internal.Ingress, "GET", path + "/", "valid", 404},
		{router.Internal.Ingress, "OPTIONS", path, "valid", 405},
		{router.Internal.Ingress, "OPTIONS", "/api/web/public/ping", "valid", 404},
		{router.Internal.Ingress, "GET", "/openapi.json", "valid", 404},
		{router.Internal.Ingress, "GET", "/swagger/", "valid", 404},
		{router.Internal.Ingress, "GET", "/health/ready", testHealthcheckToken, 404},
	} {
		request := httptest.NewRequest(tc.method, tc.path, nil)
		request.Header.Set("Origin", origin)
		request.Header.Set("Access-Control-Request-Method", "GET")
		request.Header.Set("Authorization", "Bearer "+tc.auth)
		response := httptest.NewRecorder()
		tc.handler.ServeHTTP(response, request)
		if response.Code != tc.status || tc.status == 200 && response.Body.String() != `"42"` {
			t.Errorf("%s %s = %d %s, want %d", tc.method, tc.path, response.Code, response.Body, tc.status)
		}
	}
}

func TestInternalProxyAlwaysExcludesPrivateRoutes(t *testing.T) {
	t.Parallel()
	router := newRouterWithConfig(t, testHTTPConfig(), nil, io.Discard)
	for _, tc := range []struct {
		handler http.Handler
		marker  []string
		status  int
	}{
		{router.Internal, nil, 204},
		{router.Internal, []string{"nginx"}, 404},
		{router.Internal, []string{""}, 404},
		{router.Internal, []string{"spoof", "nginx"}, 404},
		{router.Web, nil, 404},
		{router.Auth, nil, 404},
		{router.External, nil, 404},
	} {
		request := httptest.NewRequest("GET", "/health/live", nil)
		request.Header.Set("Authorization", "Bearer "+testHealthcheckToken)
		for _, value := range tc.marker {
			request.Header.Add("X-HeyBlog-Ingress", value)
		}
		response := httptest.NewRecorder()
		tc.handler.ServeHTTP(response, request)
		if response.Code != tc.status {
			t.Errorf("health %T marker %q = %d, want %d", tc.handler, tc.marker, response.Code, tc.status)
		}
	}
}
