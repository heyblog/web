package taskcenter

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"heyblog.local/edgerequest"

	"heyblog-api/internal/platform/apperror"
	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
)

type publicSigningConfig struct {
	JWKSURL       string `json:"jwks_url"`
	Algorithm     string `json:"algorithm"`
	MaxAgeSeconds int    `json:"max_age_seconds"`
	CacheControl  string `json:"cache_control"`
	machineKeySet
}

type signingKeyRequest struct{}

type verifyInput struct {
	Body struct {
		Token  string `json:"token" maxLength:"16384"`
		Method string `json:"method,omitempty" enum:",GET,HEAD"`
		URL    string `json:"url,omitempty" maxLength:"16384"`
	}
}

func registerSigningRoutes(api huma.API, r Routes) {
	httpapi.RegisterWeb(api, r.operation("get-request-signing-policy", "GET", "request-signing/policy"), func(ctx context.Context, _ *emptyInput) (*output[Policy], error) {
		if _, err := r.authorize(ctx, true); err != nil {
			return nil, err
		}
		return response(r.Signing.Policy(ctx))
	})
	httpapi.RegisterWeb(api, r.operation("set-request-signing-policy", "PUT", "request-signing/policy"), func(ctx context.Context, in *bodyInput[Policy]) (*output[Policy], error) {
		return signingMutation(ctx, r, in.Key, "policy", in.Body, func(signing *Signing, actor string) (Policy, error) {
			if err := signing.SetPolicy(ctx, actor, in.Body); err != nil {
				return Policy{}, err
			}
			return signing.Policy(ctx)
		})
	})
	httpapi.RegisterWeb(api, r.operation("list-request-signing-keys", "GET", "request-signing/keys"), func(ctx context.Context, _ *emptyInput) (*output[[]SigningKey], error) {
		if _, err := r.authorize(ctx, true); err != nil {
			return nil, err
		}
		return response(r.Signing.Keys(ctx, false))
	})

	httpapi.RegisterWeb(api, r.operation("request-signing-status", "GET", "request-signing/status"), func(ctx context.Context, _ *emptyInput) (*output[SigningStatus], error) {
		if _, err := r.authorize(ctx, true); err != nil {
			return nil, err
		}
		return response(r.Signing.Status(ctx))
	})
	for _, operation := range []struct {
		name, path        string
		publish, activate bool
	}{
		{"generate", "keys", false, false}, {"prepare", "publish", true, false}, {"rotate", "rotate", true, true},
	} {
		httpapi.RegisterWeb(api, r.operation(operation.name+"-request-signing-key", "POST", "request-signing/"+operation.path), func(ctx context.Context, in *bodyInput[signingKeyRequest]) (*output[accepted], error) {
			return signingMutation(ctx, r, in.Key, operation.name, in.Body, func(signing *Signing, actor string) (accepted, error) {
				id, err := signing.issue(ctx, actor, operation.publish, operation.activate)
				return accepted{id}, err
			})
		})
	}
	for _, action := range []string{"publish", "activate", "revoke"} {
		httpapi.RegisterWeb(api, r.operation(action+"-request-signing-key", "POST", "request-signing/keys/{id}/"+action), func(ctx context.Context, in *controlInput) (*output[accepted], error) {
			return signingMutation(ctx, r, in.Key, action+":"+in.ID, in.ID, func(signing *Signing, actor string) (accepted, error) {
				return accepted{in.ID}, signing.Transition(ctx, actor, in.ID, action)
			})
		})
	}
	httpapi.RegisterWeb(api, r.operation("list-request-signing-events", "GET", "request-signing/events"), func(ctx context.Context, _ *emptyInput) (*output[[]SigningEvent], error) {
		if _, err := r.authorize(ctx, true); err != nil {
			return nil, err
		}
		return response(r.Signing.Events(ctx))
	})
	public := func(id, method, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: "/api/web/public/request-signing/" + path, Middlewares: huma.Middlewares{httpapi.HumaWebAuthorization(r.WebToken)}, Errors: []int{401, 422, 429, 500, 503}}
	}
	httpapi.RegisterWeb(api, public("public-request-signing-config", "GET", "config"), func(ctx context.Context, _ *emptyInput) (*output[publicSigningConfig], error) {
		keys, err := r.Repository.keySet(ctx, proofPath)
		return response(publicSigningConfig{JWKSURL: r.PublicOrigin + proofPath, Algorithm: "ES256", MaxAgeSeconds: 300, CacheControl: keyCache, machineKeySet: keys}, err)
	})
	httpapi.RegisterWeb(api, public("public-request-signing-keys", "GET", "keys"), func(ctx context.Context, _ *emptyInput) (*output[[]SigningKey], error) {
		return response(r.Signing.Keys(ctx, true))
	})
	httpapi.RegisterWeb(api, public("public-request-signing-jwks", "GET", "jwks"), func(ctx context.Context, _ *emptyInput) (*output[PublicKeySet], error) {
		return response(r.Signing.JWKS(ctx))
	})
	httpapi.RegisterWeb(api, public("verify-request-signature", "POST", "verify"), func(ctx context.Context, in *verifyInput) (*output[ProofCheck], error) {
		if err := r.limit(ctx, "proof-ip", httpapi.NativeContext(ctx).ClientIP(), 120); err != nil {
			return nil, err
		}
		if cookie, err := httpapi.Request(ctx).Cookie("heyblog_access_token"); err == nil && cookie.Value != "" {
			if err := r.limit(ctx, "proof-session", cookie.Value, 60); err != nil {
				return nil, err
			}
		}
		if (in.Body.Method == "") != (in.Body.URL == "") {
			return nil, invalid(errors.New("method and URL must be supplied together"))
		}
		if in.Body.URL != "" {
			normalized, err := edgerequest.NormalizeURL(in.Body.URL)
			if err != nil || strings.Contains(in.Body.URL, "#") {
				return nil, invalid(errors.New("invalid observed URL"))
			}
			in.Body.URL = normalized
		}
		check, err := r.Signing.Verify(ctx, in.Body.Token)
		if check.Claims != nil {
			if u, e := url.Parse(check.Claims.URL); e == nil && u.Hostname() != "" {
				if err := r.limit(ctx, "proof-site", strings.ToLower(u.Hostname()), 600); err != nil {
					return nil, err
				}
			}
		}
		check.Binding = "unbound"
		if check.Claims != nil && in.Body.Method != "" {
			check.Binding = "mismatch"
			if check.Claims.Method == in.Body.Method && check.Claims.URL == in.Body.URL {
				check.Binding = "matched"
			}
		}
		return response(check, err)
	})
}

func signingMutation[T any](ctx context.Context, r Routes, key, operation string, payload any, fn func(*Signing, string) (T, error)) (*output[T], error) {
	user, err := r.authorize(ctx, true)
	if err != nil {
		return nil, err
	}
	digest, err := payloadDigest(payload)
	if err != nil {
		return nil, err
	}
	value, err := mutate(ctx, r.Repository, mutation[T]{Scope: user.ID + ":signing:" + operation, Key: key, Digest: digest},
		func(repo *Repository) (T, error) { return fn(NewSigning(repo, r.Signing.master), user.ID) })
	var failure *apperror.Error
	if (operation == "rotate" || operation == "prepare" || strings.HasPrefix(operation, "activate:")) && errors.As(err, &failure) && (failure.Code() == "signing_key_invalid" || failure.Code() == "master_key_missing") {
		if auditErr := r.Repository.transaction(ctx, func(tx pgx.Tx) error { return rotationFailure(ctx, tx, user.ID, r.Repository.now(), err) }); auditErr != nil {
			return nil, auditErr
		}
	}
	return response(value, err)
}
