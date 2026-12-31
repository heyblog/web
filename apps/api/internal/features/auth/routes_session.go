package auth

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"heyblog-api/internal/platform/httpapi"
	"heyblog-api/internal/platform/ratelimit"
)

func registerSessionRoutes(api huma.API, service *Service, limiter mailRateLimiter, authOnly, shared, web authOperationBuilder) {
	authErrors := []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusConflict,
		http.StatusUnprocessableEntity,
		http.StatusTooManyRequests,
		http.StatusServiceUnavailable,
	}
	operation := func(build authOperationBuilder, id, method, path, summary string) huma.Operation {
		return build(huma.Operation{
			OperationID: id,
			Method:      method,
			Path:        path,
			Summary:     summary,
			Tags:        []string{"authentication"},
			Errors:      authErrors,
		})
	}

	registerOperation := operation(authOnly, "register-user", http.MethodPost, "/api/web/auth/register", "Register a user")
	registerOperation.DefaultStatus = http.StatusAccepted
	httpapi.RegisterAuth(api, registerOperation, func(ctx context.Context, input *bodyInput[registerRequest]) (*acceptedOutput, error) {
		if err := enforceMailRequest(ctx, limiter, input.Body.Email); err != nil {
			return nil, err
		}
		if err := service.Register(ctx, input.Body.Username, input.Body.Email, input.Body.Password); err != nil {
			return nil, mapError(err)
		}
		return &acceptedOutput{Body: acceptedResponseBody{Status: "verification_required"}}, nil
	})

	httpapi.RegisterAuth(api, operation(authOnly, "login-user", http.MethodPost, "/api/web/auth/login", "Log in"), func(ctx context.Context, input *bodyInput[loginRequest]) (*userOutput, error) {
		policy := ratelimit.Policy{Name: "auth-login-account", Capacity: 10, RefillTokens: 10, RefillInterval: 10 * time.Minute}
		user, cookies, err := service.Login(ctx, input.Body.Identifier, input.Body.Password, func(account string) error {
			decision, err := limiter.Allow(ctx, account, policy)
			if err != nil {
				return httpapi.EnforceRateLimitDecisionForRequest(ctx, decision, err)
			}
			// Only expose IP limits. Account quotas would reveal password-enabled accounts.
			if !decision.Allowed {
				return invalidCredentials()
			}
			return nil
		})
		if err != nil {
			return nil, mapError(err)
		}
		return &userOutput{
			CacheControl: "no-store",
			SetCookie:    cookieValues(cookies, service.config),
			Body:         userResponseBody{User: user},
		}, nil
	})

	currentOperation := operation(shared, "get-current-user", http.MethodGet, "/api/web/auth/me", "Get the current user")
	currentOperation.Security = eitherCredential("accessCookie")
	httpapi.RegisterAuth(api, currentOperation, func(ctx context.Context, _ *emptyInput) (*userOutput, error) {
		user, err := service.CurrentSession(ctx, httpapi.Request(ctx))
		if err != nil {
			return nil, mapError(err)
		}
		return &userOutput{CacheControl: "no-store", Body: userResponseBody{User: user}}, nil
	})

	refreshOperation := operation(shared, "refresh-session", http.MethodPost, "/api/web/auth/refresh", "Refresh the session")
	refreshOperation.Security = eitherCredential("refreshCookie")
	httpapi.RegisterAuth(api, refreshOperation, func(ctx context.Context, _ *emptyInput) (*userOutput, error) {
		user, cookies, err := service.Refresh(ctx, httpapi.Request(ctx))
		if err != nil {
			return nil, mapError(err)
		}
		return &userOutput{
			CacheControl: "no-store",
			SetCookie:    cookieValues(cookies, service.config),
			Body:         userResponseBody{User: user},
		}, nil
	})

	logoutOperation := operation(shared, "logout-user", http.MethodPost, "/api/web/auth/logout", "Log out")
	logoutOperation.DefaultStatus = http.StatusNoContent
	httpapi.RegisterAuth(api, logoutOperation, func(ctx context.Context, _ *emptyInput) (*noContentOutput, error) {
		if err := service.Logout(ctx, httpapi.Request(ctx)); err != nil {
			return nil, mapError(err)
		}
		return &noContentOutput{
			Status:       http.StatusNoContent,
			CacheControl: "no-store",
			SetCookie:    clearedCookieValues(service.config),
		}, nil
	})

	registerNoContentBodyRoute(api, service, limiter, operation, authOnly, web)
}

func registerNoContentBodyRoute(
	api huma.API,
	service *Service,
	limiter mailRateLimiter,
	operation func(authOperationBuilder, string, string, string, string) huma.Operation,
	authOnly, web authOperationBuilder,
) {
	type noContentHandler[T any] func(context.Context, T) error
	register := func(id, path, summary string, handler noContentHandler[emailRequest]) {
		op := operation(authOnly, id, http.MethodPost, path, summary)
		op.DefaultStatus = http.StatusNoContent
		httpapi.RegisterAuth(api, op, func(ctx context.Context, input *bodyInput[emailRequest]) (*noContentOutput, error) {
			if err := handler(ctx, input.Body); err != nil {
				return nil, err
			}
			return &noContentOutput{Status: http.StatusNoContent}, nil
		})
	}

	verifyOperation := operation(authOnly, "verify-email", http.MethodPost, "/api/web/auth/verify-email", "Verify an email address")
	verifyOperation.DefaultStatus = http.StatusNoContent
	httpapi.RegisterAuth(api, verifyOperation, func(ctx context.Context, input *bodyInput[verifyRequest]) (*noContentOutput, error) {
		if err := service.VerifyEmail(ctx, input.Body.Email, input.Body.Code); err != nil {
			return nil, mapError(err)
		}
		return &noContentOutput{Status: http.StatusNoContent}, nil
	})

	register("resend-email-verification", "/api/web/auth/verify-email/resend", "Resend email verification", func(ctx context.Context, input emailRequest) error {
		if err := enforceMailRequest(ctx, limiter, input.Email); err != nil {
			return err
		}
		return mapOptionalError(service.ResendVerification(ctx, input.Email))
	})
	register("request-password-reset", "/api/web/auth/password/forgot", "Request a password reset", func(ctx context.Context, input emailRequest) error {
		if err := enforceMailRequest(ctx, limiter, input.Email); err != nil {
			return err
		}
		outcome, err := service.ForgotPassword(ctx, input.Email)
		level := slog.LevelInfo
		if err != nil {
			level = slog.LevelWarn
		}
		httpapi.LogEvent(ctx, httpapi.Event{
			Name: "password_reset_request", Message: "Password reset request completed", Level: level,
			Attributes: []slog.Attr{slog.String("outcome", string(outcome))},
		})
		return mapOptionalError(err)
	})

	resetOperation := operation(authOnly, "reset-password", http.MethodPost, "/api/web/auth/password/reset", "Reset a password")
	resetOperation.DefaultStatus = http.StatusNoContent
	httpapi.RegisterAuth(api, resetOperation, func(ctx context.Context, input *bodyInput[resetRequest]) (*noContentOutput, error) {
		if err := service.ResetPassword(ctx, input.Body.Token, input.Body.Password); err != nil {
			return nil, mapError(err)
		}
		return &noContentOutput{Status: http.StatusNoContent}, nil
	})

	setPasswordOperation := operation(web, "set-password", http.MethodPost, "/api/web/auth/password", "Set or change the password")
	setPasswordOperation.Security = []map[string][]string{{"webToken": {}, "accessCookie": {}}}
	httpapi.RegisterWeb(api, setPasswordOperation, func(ctx context.Context, input *bodyInput[setPasswordRequest]) (*userOutput, error) {
		policy := ratelimit.Policy{Name: "auth-set-password-account", Capacity: 5, RefillTokens: 5, RefillInterval: 10 * time.Minute}
		user, cookies, err := service.SetPassword(ctx, httpapi.Request(ctx), input.Body.CurrentPassword, input.Body.NextPassword, func(account string) error {
			return enforceAccountRate(ctx, limiter, account, policy)
		})
		if err != nil {
			return nil, mapError(err)
		}
		return &userOutput{
			CacheControl: "no-store",
			SetCookie:    cookieValues(cookies, service.config),
			Body:         userResponseBody{User: user},
		}, nil
	})
}

func mapOptionalError(err error) error {
	if err == nil {
		return nil
	}
	return mapError(err)
}
