package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"heyblog-api/internal/platform/httpapi"
	"heyblog-api/internal/platform/ratelimit"
)

type authOperationBuilder func(huma.Operation) huma.Operation

func RegisterRoutes(api huma.API, service *Service, webToken, authToken string) error {
	if service == nil {
		return errors.New("auth service is required")
	}
	if webToken == "" || authToken == "" || webToken == authToken {
		return errors.New("distinct web and auth service credentials are required")
	}
	limiter := ratelimit.New(service.redis)
	policies := map[string]ratelimit.Policy{
		"/api/web/auth/sso/authorize":                   {Name: "sso-authorize", Capacity: 30, RefillTokens: 30, RefillInterval: time.Minute},
		"/api/web/auth/sso/exchange":                    {Name: "sso-exchange", Capacity: 30, RefillTokens: 30, RefillInterval: time.Minute},
		"/api/web/management/users/{id}/password-reset": {Name: "management-password-mail", Capacity: 3, RefillTokens: 3, RefillInterval: 10 * time.Minute},
		"/api/web/management/users/{id}/verification":   {Name: "management-verification-mail", Capacity: 3, RefillTokens: 3, RefillInterval: 10 * time.Minute},
		"/api/web/auth/login":                           {Name: "auth-login", Capacity: 10, RefillTokens: 10, RefillInterval: time.Minute},
		"/api/web/auth/register":                        {Name: "auth-register", Capacity: 5, RefillTokens: 5, RefillInterval: 10 * time.Minute},
		"/api/web/auth/verify-email":                    {Name: "auth-verify", Capacity: 10, RefillTokens: 10, RefillInterval: 10 * time.Minute},
		"/api/web/auth/verify-email/resend":             {Name: "auth-resend", Capacity: 3, RefillTokens: 3, RefillInterval: 10 * time.Minute},
		"/api/web/auth/password/forgot":                 {Name: "auth-forgot", Capacity: 3, RefillTokens: 3, RefillInterval: 10 * time.Minute},
		"/api/web/auth/password/reset":                  {Name: "auth-reset", Capacity: 5, RefillTokens: 5, RefillInterval: 10 * time.Minute},
		"/api/web/auth/password":                        {Name: "auth-set-password", Capacity: 10, RefillTokens: 10, RefillInterval: time.Minute},
		emailChangePath:                                 {Name: "auth-email-change", Capacity: 60, RefillTokens: 60, RefillInterval: time.Minute},
		emailChangePath + "/send-code":                  {Name: "auth-email-change-send", Capacity: 10, RefillTokens: 10, RefillInterval: time.Minute},
		emailChangePath + "/verify-code":                {Name: "auth-email-change-verify", Capacity: 30, RefillTokens: 30, RefillInterval: time.Minute},
		emailChangePath + "/verify-password":            {Name: "auth-email-change-password", Capacity: 10, RefillTokens: 10, RefillInterval: time.Minute},
		emailChangePath + "/complete":                   {Name: "auth-email-change-complete", Capacity: 10, RefillTokens: 10, RefillInterval: time.Minute},
		"/api/web/auth/refresh":                         {Name: "auth-refresh", Capacity: 30, RefillTokens: 30, RefillInterval: time.Minute},
		"/api/web/auth/blogsclub/start":                 {Name: "auth-blogsclub", Capacity: 10, RefillTokens: 10, RefillInterval: time.Minute},
		"/api/web/auth/github/start":                    {Name: "auth-github", Capacity: 10, RefillTokens: 10, RefillInterval: time.Minute},
	}
	builder := func(guard func(huma.Context, func(huma.Context)), security []map[string][]string) authOperationBuilder {
		return func(operation huma.Operation) huma.Operation {
			if operation.Security == nil {
				operation.Security = security
			}
			operation.Middlewares = huma.Middlewares{guard}
			if policy, exists := policies[operation.Path]; exists {
				operation.Middlewares = append(operation.Middlewares, httpapi.HumaRateLimit(limiter, policy))
			}
			if operation.MaxBodyBytes == 0 && operation.Method != http.MethodGet {
				operation.MaxBodyBytes = 64 << 10
			}
			return operation
		}
	}
	web := builder(httpapi.HumaWebAuthorization(webToken), []map[string][]string{{"webToken": {}}})
	authOnly := builder(serviceGuard("", authToken), []map[string][]string{{"authWebToken": {}}})
	shared := builder(serviceGuard(webToken, authToken), eitherCredential(""))
	registerSessionRoutes(api, service, limiter, authOnly, shared, web)
	registerSSORoutes(api, service, shared)
	registerOAuthRoutes(api, service, shared, web)
	registerManagementRoutes(api, service, web)
	registerProfileRoutes(api, service, web)
	registerEmailChangeRoutes(api, service, limiter, web)
	return nil
}
