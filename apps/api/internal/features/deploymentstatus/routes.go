package deploymentstatus

import (
	"context"
	"errors"
	"net/http"

	"heyblog-api/internal/features/auth"
	"heyblog-api/internal/platform/apperror"
	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
)

const Path = "/api/web/management/deployment-status"

type Authenticator interface {
	Current(context.Context, *http.Request) (auth.User, error)
}

type output struct {
	CacheControl string `header:"Cache-Control"`
	Body         DeploymentStatus
}

type emptyInput struct{}

func RegisterRoutes(api huma.API, service *Service, authentication Authenticator, webToken string) {
	operation := huma.Operation{
		OperationID: "deployment-status",
		Method:      http.MethodGet,
		Path:        Path,
		Summary:     "Read deployment status",
		Tags:        []string{"deployment status"},
		Errors:      []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusServiceUnavailable},
		Security:    []map[string][]string{{"webToken": {}, "accessCookie": {}}},
		Middlewares: huma.Middlewares{httpapi.HumaWebAuthorization(webToken)},
	}
	httpapi.RegisterWeb(api, operation, func(ctx context.Context, _ *emptyInput) (*output, error) {
		user, err := authentication.Current(ctx, httpapi.Request(ctx))
		if err != nil {
			return nil, authenticationError(err)
		}
		if !user.Active || user.Role != auth.RoleSysAdmin {
			return nil, apperror.New(apperror.KindForbidden, "deployment_status_forbidden", "system administrator access is required")
		}
		return &output{CacheControl: "private, no-store", Body: service.Status(ctx)}, nil
	})
}

func authenticationError(err error) error {
	var failure *auth.AuthError
	if errors.As(err, &failure) {
		kind := apperror.KindUnauthorized
		if failure.StatusCode == http.StatusForbidden {
			kind = apperror.KindForbidden
		}
		return apperror.New(kind, failure.Code, failure.Message)
	}
	return apperror.Wrap(err, apperror.KindUnavailable, "deployment_status_unavailable", "deployment status is temporarily unavailable", "deployment status")
}
