package bootstrap

import (
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"heyblog-api/internal/features/publicview"
	"heyblog-api/internal/platform/httpapi"
)

func TestPublicListenerRoutes(t *testing.T) {
	t.Parallel()
	cfg := applicationTestConfig()
	cfg.Edge.WorkerToken = "worker-token"
	cfg.HTTP.CORS.AllowOrigins = []string{"https://web.example.test"}
	deps := &stubRuntimeDependencies{pool: &pgxpool.Pool{}, cache: &redis.Client{}, views: publicview.New(nil, nil)}
	router, err := newApplicationHandler(httpapi.Options{
		Mode: cfg.Mode, HTTP: cfg.HTTP, Logger: discardLogger(),
		HealthcheckToken: cfg.HealthcheckToken, WebToken: cfg.WebToken,
	}, deps, cfg)
	if err != nil {
		t.Fatal(err)
	}
	internal := []string{
		"GET /.well-known/heyblog-edge-jwks.json",
		"POST /api/edge/challenge", "POST /api/edge/consume", "POST /api/edge/advance",
		"GET /api/internal/v1/site-checks/sites",
		"GET /api/internal/v1/site-checks/sites/:id",
		"GET /api/internal/v1/site-checks/options",
		"GET /api/internal/v1/site-checks/delivery",
		"GET /api/internal/v1/site-checks/history",
		"POST /api/internal/v1/site-checks/authorize",
		"POST /api/internal/v1/site-checks/cooldown",
		"POST /api/internal/v1/site-checks/preview",
		"POST /api/internal/v1/site-checks/apply",
	}
	external := []string{"GET /.well-known/heyblog-proof-jwks.json"}
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		external = append(external, method+" /api/external/v1/example")
	}
	checkRoutes := func(engine *gin.Engine, want []string) {
		t.Helper()
		var got []string
		for _, route := range engine.Routes() {
			got = append(got, route.Method+" "+route.Path)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("public routes = %v, want %v", got, want)
		}
	}
	checkRoutes(router.Auth, []string{
		"POST /api/web/auth/register", "POST /api/web/auth/login", "POST /api/web/auth/logout",
		"POST /api/web/auth/verify-email", "POST /api/web/auth/verify-email/resend",
		"POST /api/web/auth/password/forgot", "POST /api/web/auth/password/reset",
		"GET /api/web/auth/me", "POST /api/web/auth/refresh",
		"GET /api/web/auth/github/start", "GET /api/web/auth/github/callback",
		"GET /api/web/auth/blogsclub/start", "GET /api/web/auth/blogsclub/callback",
		"POST /api/web/auth/sso/authorize", "POST /api/web/auth/sso/exchange",
	})
	checkRoutes(router.External, external)
	checkRoutes(router.Internal.Ingress, internal)
	for _, path := range []string{"/api/internal/v1/tasks/register", "/api/internal/v1/tasks/probes/claim"} {
		for _, method := range []string{"POST", "OPTIONS"} {
			request := httptest.NewRequest(method, path, nil)
			request.Header.Set("Authorization", "Bearer "+cfg.Edge.WorkerToken)
			request.Header.Set("Origin", cfg.HTTP.CORS.AllowOrigins[0])
			request.Header.Set("Access-Control-Request-Method", "GET")
			response := httptest.NewRecorder()
			request.Header.Set("X-HeyBlog-Ingress", "nginx")
			router.Internal.ServeHTTP(response, request)
			if response.Code != 404 {
				t.Errorf("%s %s = %d, want 404", method, path, response.Code)
			}
		}
	}
}
