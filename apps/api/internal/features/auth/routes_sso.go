package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"

	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
)

type audienceKey struct{}

const (
	webAudience  = "web"
	authAudience = "auth"
)

// Account and management handlers are Web-only. Only the Auth listener can
// establish an Auth audience, after checking its separate service credential.
func sessionAudience(ctx context.Context) string {
	if ctx.Value(audienceKey{}) == authAudience {
		return authAudience
	}
	return webAudience
}

func matchesOAuthAudience(ctx context.Context, intent string) bool {
	audience, ok := ctx.Value(audienceKey{}).(string)
	return !ok || (audience == authAudience) == (intent == "login")
}

func eitherCredential(cookie string) []map[string][]string {
	security := []map[string][]string{{"webToken": {}}, {"authWebToken": {}}}
	if cookie != "" {
		for _, requirement := range security {
			requirement[cookie] = []string{}
		}
	}
	return security
}

func serviceGuard(webToken, authToken string) func(huma.Context, func(huma.Context)) {
	expected := sha256.Sum256([]byte(authToken))
	checkAuth := httpapi.HumaWebAuthorization(authToken)
	checkWeb := httpapi.HumaWebAuthorization(webToken)
	return func(ctx huma.Context, next func(huma.Context)) {
		supplied := sha256.Sum256([]byte(ctx.Header(httpapi.WebTokenHeader)))
		if webToken == "" || subtle.ConstantTimeCompare(supplied[:], expected[:]) == 1 {
			checkAuth(huma.WithValue(ctx, audienceKey{}, authAudience), next)
			return
		}
		checkWeb(huma.WithValue(ctx, audienceKey{}, webAudience), next)
	}
}

type ssoAuthorization struct {
	State     string `json:"state" pattern:"^[A-Za-z0-9_-]{32,128}$"`
	Challenge string `json:"challenge" pattern:"^[A-Za-z0-9_-]{43}$"`
}
type ssoExchange struct {
	State    string `json:"state" pattern:"^[A-Za-z0-9_-]{32,128}$"`
	Verifier string `json:"verifier" pattern:"^[A-Za-z0-9._~-]{43,128}$"`
	Code     string `json:"code" pattern:"^[A-Za-z0-9_-]{43}$"`
}
type ssoCode struct {
	Code string `json:"code"`
}
type ssoOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         ssoCode
}

func registerSSORoutes(api huma.API, service *Service, build authOperationBuilder) {
	op := func(action, summary string) huma.Operation {
		return build(huma.Operation{OperationID: action + "-sso", Method: http.MethodPost, Path: "/api/web/auth/sso/" + action, Summary: summary, Tags: []string{"authentication"}, Errors: []int{401, 422, 429, 503}})
	}
	authorize := op("authorize", "Authorize a single sign-on to the other site")
	authorize.Security = eitherCredential("accessCookie")
	httpapi.RegisterAuth(api, authorize, func(ctx context.Context, in *bodyInput[ssoAuthorization]) (*ssoOutput, error) {
		code, err := service.authorizeSSO(ctx, httpapi.Request(ctx), in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &ssoOutput{CacheControl: "no-store", Body: ssoCode{Code: code}}, nil
	})
	httpapi.RegisterAuth(api, op("exchange", "Exchange a one-time code for a local session"), func(ctx context.Context, in *bodyInput[ssoExchange]) (*userOutput, error) {
		user, tokens, err := service.exchangeSSO(ctx, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &userOutput{CacheControl: "no-store", SetCookie: cookieValues(tokens, service.config), Body: userResponseBody{User: user}}, nil
	})
}
