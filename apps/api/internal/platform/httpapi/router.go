package httpapi

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gin-gonic/gin"

	"heyblog-api/internal/platform/apperror"
	"heyblog-api/internal/platform/config"
)

type Options struct {
	Mode               config.Mode
	HTTP               config.HTTPConfig
	Logger             *slog.Logger
	Health             *Health
	HealthcheckToken   string
	WebToken           string
	BodyLimitOverrides map[Route]int64
}

type Route struct {
	Method string
	Path   string
}

type endpointAudience uint8

const (
	endpointAudienceWeb endpointAudience = iota + 1
	endpointAudiencePublic
)

func NewRouter(options Options) (*Router, error) {
	if options.HealthcheckToken == "" {
		return nil, fmt.Errorf("healthcheck token is required")
	}
	if options.WebToken == "" {
		return nil, fmt.Errorf("web token is required")
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if options.Mode == config.ModeProduction {
		gin.SetMode(gin.ReleaseMode)
	}

	router := &Router{
		Engine: gin.New(), Auth: gin.New(), Web: gin.New(), External: gin.New(),
		Internal: &InternalRouter{Direct: gin.New(), Ingress: gin.New()},
	}
	for _, listener := range []*gin.Engine{router.Engine, router.Auth, router.Web, router.External, router.Internal.Direct, router.Internal.Ingress} {
		listener.RedirectTrailingSlash = false
		listener.HandleMethodNotAllowed = true
		if err := listener.SetTrustedProxies(options.HTTP.TrustedProxies); err != nil {
			return nil, fmt.Errorf("configure trusted proxies: %w", err)
		}
		listener.Use(errorBoundary(logger), requestIDMiddleware(), securityHeadersMiddleware())
		listener.NoRoute(Adapt(func(*Context) (Response, error) {
			return Response{}, apperror.New(apperror.KindNotFound, apperror.CodeNotFound, "the requested resource was not found")
		}))
		listener.NoMethod(Adapt(func(*Context) (Response, error) {
			return Response{}, apperror.New(apperror.KindMethodNotAllowed, apperror.CodeMethodNotAllowed, "the method is not allowed for this resource")
		}))
	}

	cors := corsMiddleware(options.HTTP.CORS)
	bodyLimit := bodyLimitMiddleware(options.HTTP.MaxBodyBytes, options.BodyLimitOverrides)
	router.Use(cors, bodyLimit)
	// Network listeners apply CORS only to matched methods. Unknown OPTIONS
	// requests must reach the normal not-found or method-not-allowed boundary.
	router.API = newContractAPI(router, logger, cors, bodyLimit)

	health := options.Health
	if health == nil {
		health = NewHealth(nil, 0)
	}
	type pingInput struct{}
	type pingOutput struct {
		Body struct {
			Message string `json:"message"`
		}
	}
	RegisterWeb(router.API, huma.Operation{
		OperationID: "ping",
		Method:      http.MethodGet,
		Path:        "/api/web/public/ping",
		Summary:     "Ping the API",
		Tags:        []string{"system"},
		Errors:      []int{http.StatusUnauthorized},
		Security:    []map[string][]string{{"webToken": {}}},
		Middlewares: huma.Middlewares{HumaWebAuthorization(options.WebToken)},
	}, func(context.Context, *pingInput) (*pingOutput, error) {
		output := &pingOutput{}
		output.Body.Message = "pong"
		return output, nil
	})

	type healthInput struct{}
	type healthOutput struct {
		Status       int    `status:"204"`
		CacheControl string `header:"Cache-Control"`
	}
	healthMiddleware := huma.Middlewares{HumaBearerAuthorization(options.HealthcheckToken, "heyblog-health")}
	healthSecurity := []map[string][]string{{"healthBearer": {}}}
	RegisterPrivate(router.API, huma.Operation{
		OperationID:   "get-health-liveness",
		Method:        http.MethodGet,
		Path:          "/health/live",
		DefaultStatus: http.StatusNoContent,
		Summary:       "Check process liveness",
		Tags:          []string{"health"},
		Errors:        []int{http.StatusUnauthorized},
		Security:      healthSecurity,
		Middlewares:   healthMiddleware,
	}, func(context.Context, *healthInput) (*healthOutput, error) {
		return &healthOutput{Status: http.StatusNoContent, CacheControl: "no-store"}, nil
	})
	RegisterPrivate(router.API, huma.Operation{
		OperationID:   "get-health-readiness",
		Method:        http.MethodGet,
		Path:          "/health/ready",
		DefaultStatus: http.StatusNoContent,
		Summary:       "Check dependency readiness",
		Tags:          []string{"health"},
		Errors:        []int{http.StatusUnauthorized, http.StatusServiceUnavailable},
		Security:      healthSecurity,
		Middlewares:   healthMiddleware,
	}, func(ctx context.Context, _ *healthInput) (*healthOutput, error) {
		if err := health.Ready(ctx); err != nil {
			return nil, apperror.Wrap(
				err,
				apperror.KindUnavailable,
				apperror.CodeServiceUnavailable,
				"service is not ready",
				"check service readiness",
			)
		}
		return &healthOutput{Status: http.StatusNoContent, CacheControl: "no-store"}, nil
	})

	registerOpenAPIRoutes(router, options.Mode)
	return router, nil
}

func adaptApplicationEndpoint(
	audience endpointAudience,
	webToken string,
	endpoint Endpoint,
) (gin.HandlerFunc, error) {
	switch audience {
	case endpointAudienceWeb:
		return Adapt(Chain(endpoint, webAuthorization(webToken))), nil
	case endpointAudiencePublic:
		return Adapt(endpoint), nil
	default:
		return nil, fmt.Errorf("unsupported endpoint audience: %d", audience)
	}
}
