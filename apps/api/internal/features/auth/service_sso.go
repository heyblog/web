package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
)

type ssoGrant struct {
	Source      string
	SessionID   string
	UserID      string
	AuthVersion int32
	Challenge   string
	State       string
}

func (service *Service) grantKey(code string) string {
	return "heyblog:auth:sso:" + digestToken(service.config.AccessSecret, code)
}

func (service *Service) authorizeSSO(ctx context.Context, request *http.Request, input ssoAuthorization) (string, error) {
	claims, err := service.sessionClaims(request, "access")
	if err != nil {
		return "", err
	}
	source := sessionAudience(ctx)
	if _, _, err = service.loadSession(ctx, claims, "access", source); err != nil {
		return "", err
	}
	grant := ssoGrant{Source: source, SessionID: claims.SessionID, UserID: claims.Subject, AuthVersion: claims.AuthVersion, Challenge: input.Challenge, State: input.State}
	raw, err := json.Marshal(grant)
	if err != nil {
		return "", err
	}
	code, err := randomToken(32)
	if err != nil {
		return "", err
	}
	if err = service.redis.Set(ctx, service.grantKey(code), raw, time.Minute).Err(); err != nil {
		return "", sessionUnavailable(err)
	}
	return code, nil
}

func (service *Service) exchangeSSO(ctx context.Context, input ssoExchange) (User, []string, error) {
	raw, err := service.redis.GetDel(ctx, service.grantKey(input.Code)).Bytes()
	if err != nil && !errors.Is(err, redis.Nil) {
		return User{}, nil, sessionUnavailable(err)
	}
	var grant ssoGrant
	digest := sha256.Sum256([]byte(input.Verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])
	if json.Unmarshal(raw, &grant) != nil || grant.Source == sessionAudience(ctx) || grant.State != input.State ||
		subtle.ConstantTimeCompare([]byte(challenge), []byte(grant.Challenge)) != 1 {
		return User{}, nil, newAuthError("invalid_sso_code", 401, "single sign-on is invalid or expired")
	}
	claims := tokenClaims{SessionID: grant.SessionID, Subject: grant.UserID, AuthVersion: grant.AuthVersion}
	user, source, err := service.loadSession(ctx, claims, "access", grant.Source)
	if err != nil {
		return User{}, nil, err
	}
	tokens, err := service.deriveSession(ctx, user, source, "sso")
	return user, tokens, err
}
