package taskcenter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"
)

type testAuthentication struct{ user auth.User }

func (a testAuthentication) Current(context.Context, *http.Request) (auth.User, error) {
	return a.user, nil
}
func TestTaskRoutesSeparateTaskPermissionSigningAndWorkerCredentials(t *testing.T) {
	for _, tt := range []struct {
		name, method, path, body, web, bearer string
		user                                  auth.User
		status                                int
	}{
		{name: "verification needs rate limiting", method: "POST", path: "/api/web/public/request-signing/verify", web: "web-token", body: `{"token":"invalid"}`, status: 503},
		{name: "web token required", method: "GET", path: "/api/web/management/tasks/schedules", user: auth.User{Role: auth.RoleSysAdmin}, status: 401},
		{name: "task permission required", method: "GET", path: "/api/web/management/tasks/runs", web: "web-token", user: auth.User{Role: auth.RoleAdmin}, status: 403},
		{name: "candidate requires audit permission", method: "GET", path: "/api/web/management/tasks/candidates/019f033c-2111-7000-9000-000000000001", web: "web-token", user: auth.User{Role: auth.RoleAdmin, Permissions: []auth.Permission{auth.PermissionTaskManage}}, status: 403},
		{name: "task manager cannot inspect edge keys", method: "GET", path: "/api/web/management/tasks/edge/jwks", web: "web-token", user: auth.User{Role: auth.RoleAdmin, Permissions: []auth.Permission{auth.PermissionTaskManage}}, status: 403},
		{name: "task manager cannot disable signing", method: "PUT", path: "/api/web/management/request-signing/policy", body: `{"enabled":false,"rotation_days":90,"ttl_seconds":300,"revision":1}`, web: "web-token", user: auth.User{Role: auth.RoleAdmin, Permissions: []auth.Permission{auth.PermissionTaskManage}}, status: 403},
		{name: "task manager cannot issue keys", method: "POST", path: "/api/web/management/request-signing/keys", body: `{}`, web: "web-token", user: auth.User{Role: auth.RoleAdmin, Permissions: []auth.Permission{auth.PermissionTaskManage}}, status: 403},
		{name: "task manager cannot rotate keys", method: "POST", path: "/api/web/management/request-signing/rotate", body: `{}`, web: "web-token", user: auth.User{Role: auth.RoleAdmin, Permissions: []auth.Permission{auth.PermissionTaskManage}}, status: 403},
		{name: "task manager cannot inspect signing status", method: "GET", path: "/api/web/management/request-signing/status", web: "web-token", user: auth.User{Role: auth.RoleAdmin, Permissions: []auth.Permission{auth.PermissionTaskManage}}, status: 403},
		{name: "web token is not worker token", method: "POST", path: "/api/internal/v1/tasks/claim", web: "web-token", bearer: "web-token", status: 401},
	} {
		t.Run(tt.name, func(t *testing.T) {
			router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
			if err != nil {
				t.Fatal(err)
			}
			RegisterRoutes(router.API, Routes{Auth: testAuthentication{tt.user}, WebToken: "web-token", WorkerToken: "worker-token"})
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(httpapi.WebTokenHeader, tt.web)
			if tt.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tt.bearer)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != tt.status {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestSigningDiagnosticsDoNotExposeProof(t *testing.T) {
	signing := NewSigning(&Repository{webBaseURL: "https://example.test"}, nil)
	headers := make(http.Header)
	headers.Set("User-Agent", signing.userAgent("verification", "EO", "sensitive.proof.value"))
	headers.Set("X-HeyBlog-Proof", "sensitive.proof.value")
	if got := maskedUserAgent(headers); strings.Contains(got, "sensitive") || !strings.Contains(got, "purpose=verification; edge=EO") {
		t.Fatal("diagnostics must retain request identity without the proof")
	}
	headers.Set("User-Agent", "unexpected sensitive.proof.value")
	if maskedUserAgent(headers) != "" {
		t.Fatal("unexpected identities must be omitted")
	}
}

func TestWorkerHeartbeatReturnsProtocolMismatch(t *testing.T) {
	router, err := httpapi.NewRouter(httpapi.Options{WebToken: "web-token", HealthcheckToken: "health-token", HTTP: config.HTTPConfig{MaxBodyBytes: 1 << 20}})
	if err != nil {
		t.Fatal(err)
	}
	RegisterRoutes(router.API, Routes{WebToken: "web-token", WorkerToken: "worker-token"})
	req := httptest.NewRequest(http.MethodPost, "/api/internal/v1/tasks/heartbeat",
		strings.NewReader(`{"instance_id":"019f033c-2111-7000-9000-000000000001","protocol":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer worker-token")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"worker_protocol_mismatch"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}
