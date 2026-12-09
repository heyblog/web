package deploymentstatus

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/platform/config"
	"heyblog-api/internal/platform/httpapi"

	"heyblog.local/taskprotocol"
)

type routeAuthentication struct {
	user auth.User
	err  error
}

func (authentication routeAuthentication) Current(context.Context, *http.Request) (auth.User, error) {
	return authentication.user, authentication.err
}

func deploymentRouter(t *testing.T, authentication Authenticator) *httpapi.Router {
	t.Helper()
	router, err := httpapi.NewRouter(httpapi.Options{
		Mode:             config.ModeDevelopment,
		HTTP:             config.HTTPConfig{MaxBodyBytes: 1024},
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		WebToken:         "deployment-test-web-token",
		HealthcheckToken: "deployment-test-health-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	service := newService(Build{Commit: "api-commit"}, time.Now(), checks{
		database: func(context.Context) error { return nil },
		lastBackup: func(context.Context) (*time.Time, error) {
			value := time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC)
			return &value, nil
		},
		redis:   func(context.Context) error { return nil },
		workers: func(context.Context) ([]taskprotocol.Worker, error) { return nil, nil },
	})
	RegisterRoutes(router.API, service, authentication, "deployment-test-web-token")
	return router
}

func TestDeploymentStatusRequiresWebTokenAndActiveSystemAdministrator(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, token string
		user        auth.User
		err         error
		status      int
	}{
		{name: "missing web token", user: auth.User{Role: auth.RoleSysAdmin, Active: true}, status: http.StatusUnauthorized},
		{name: "missing session", token: "deployment-test-web-token", err: &auth.AuthError{StatusCode: http.StatusUnauthorized}, status: http.StatusUnauthorized},
		{name: "delegated admin", token: "deployment-test-web-token", user: auth.User{Role: auth.RoleAdmin, Active: true}, status: http.StatusForbidden},
		{name: "inactive system admin", token: "deployment-test-web-token", user: auth.User{Role: auth.RoleSysAdmin}, status: http.StatusForbidden},
		{name: "system admin", token: "deployment-test-web-token", user: auth.User{Role: auth.RoleSysAdmin, Active: true}, status: http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, Path, nil)
			request.Header.Set(httpapi.WebTokenHeader, test.token)
			response := httptest.NewRecorder()
			deploymentRouter(t, routeAuthentication{user: test.user, err: test.err}).ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if response.Code == http.StatusOK {
				if response.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(response.Body.String(), `"last_backup_at":"2026-12-06T09:30:00Z"`) {
					t.Fatalf("unexpected successful response: headers=%v body=%s", response.Header(), response.Body.String())
				}
			}
		})
	}
}
