package siteaudit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"heyblog-api/internal/features/apikey"
	"heyblog-api/internal/platform/apperror"
	"heyblog-api/internal/platform/httpapi"
	"heyblog-api/internal/platform/ratelimit"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"heyblog.local/edgerequest"
)

type CheckSigner interface {
	SignSiteCheck(context.Context, *redis.Client, string, string, string, string, string, string, string, bool, http.Header) (edgerequest.Endpoint, http.Header, error)
}

type checkRoutes struct {
	repo   *Repository
	signer CheckSigner
	cache  *redis.Client
	auth   apikey.Authenticator
}

type checkPermitInput struct {
	Headers      map[string]string `json:"headers,omitempty"`
	ID           string            `json:"id" format:"uuid"`
	Version      string            `json:"version"`
	Platform     string            `json:"platform" enum:"CF,EO"`
	Method       string            `json:"method" enum:"GET"`
	URL          string            `json:"url" maxLength:"8192"`
	Parent       string            `json:"parent,omitempty"`
	HTTPSUpgrade bool              `json:"httpsUpgrade,omitempty"`
	HTTPFallback bool              `json:"httpFallback,omitempty"`
}

type checkPermit struct {
	Attempt  string            `json:"attempt"`
	Endpoint string            `json:"endpoint"`
	Token    string            `json:"token"`
	Headers  map[string]string `json:"headers"`
}

type CheckRequest struct {
	ID        string            `json:"id" format:"uuid"`
	Version   string            `json:"version"`
	Action    string            `json:"action" enum:"invalid,redirect"`
	TargetURL string            `json:"targetUrl,omitempty" maxLength:"8192"`
	Choices   map[string]string `json:"choices,omitempty"`
}

type checkDecision struct {
	CheckRequest
	Revision string `json:"revision" minLength:"1"`
	Key      string `json:"key" format:"uuid"`
	Mode     string `json:"mode" enum:"manual,auto"`
}

type checkQuery struct {
	Scope  string `query:"scope" enum:"all,blog" default:"all"`
	ID     string `query:"id" format:"uuid"`
	Cursor string `query:"cursor" format:"uuid"`
}

type historyQuery struct {
	Key string `query:"key" required:"true" format:"uuid"`
}

type checkHistory struct {
	Items []checkReceipt `json:"items"`
}

type checkReceipt struct {
	Key       string    `json:"key"`
	CreatedAt time.Time `json:"createdAt"`
	TargetID  string    `json:"targetId"`
}

type storedCheck struct {
	checkReceipt
	OriginalURL string `json:"originalUrl"`
	Client      string `json:"client"`
	Digest      string `json:"digest"`
}

type checkOutput[T any] struct {
	CacheControl string `header:"Cache-Control"`
	Body         T
}

type checkInput[T any] struct{ Body T }

func RegisterSiteChecks(api huma.API, repo *Repository, auth apikey.Authenticator, cache *redis.Client, signer CheckSigner) {
	r := checkRoutes{repo, signer, cache, auth}
	registerCheck(api, r, "GET", "delivery", r.delivery)
	registerCheck(api, r, "POST", "cooldown", r.cooldown)
	registerCheck(api, r, "GET", "sites", repo.checkSites)
	registerCheck(api, r, "GET", "history", repo.checkHistory)
	registerCheck(api, r, "POST", "authorize", r.authorize)
	registerCheck(api, r, "GET", "sites/{id}", repo.editDetail)
	registerCheck(api, r, "GET", "options", func(ctx context.Context, _ *struct{}) (SubmissionOptions, error) { return repo.Options(ctx) })
	registerCheck(api, r, "POST", "preview", repo.previewChange)
	registerCheck(api, r, "POST", "apply", repo.applyChange)
}

func registerCheck[I, O any](api huma.API, r checkRoutes, method, name string, fn func(context.Context, *I) (O, error)) {
	scope := apikey.ScopeSiteCheckRead
	description := ""
	if name == "apply" {
		scope = apikey.ScopeSiteCheckWrite
		description = "Apply a previewed change. Manual profile edits also require site_check.edit."
	}
	operationID := "site-check-" + name
	if name == "sites/{id}" {
		operationID = "site-check-detail"
	}
	httpapi.RegisterInternal(api, huma.Operation{
		Method: method, Path: "/api/internal/v1/site-checks/" + name,
		OperationID: operationID, Description: description, Tags: []string{"site checks"},
		Errors:   []int{400, 401, 403, 404, 409, 422, 429, 503},
		Security: []map[string][]string{{"apiBearer": {string(scope)}}},
		Middlewares: huma.Middlewares{
			apikey.HumaAuthorization(r.auth, apikey.AccessPolicy{Audiences: []apikey.Audience{apikey.AudienceInternal}, Scope: scope}),
			httpapi.HumaRateLimit(ratelimit.New(r.cache), ratelimit.Policy{Name: strings.ReplaceAll(operationID, "-", "_"), Capacity: 100, RefillTokens: 50, RefillInterval: time.Second}),
		},
	},
		func(ctx context.Context, in *I) (*checkOutput[O], error) {
			ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			out, err := fn(ctx, in)
			if err != nil {
				var expected *apperror.Error
				if errors.As(err, &expected) {
					return nil, expected
				}
				var problem *ServiceError
				if errors.As(err, &problem) || errors.Is(err, ErrSiteURLPurposeConflict) || errors.Is(err, ErrInvalidSubmission) {
					return nil, mapServiceError(err, operationID)
				}
				return nil, apperror.Wrap(err, apperror.KindUnavailable, apperror.CodeServiceUnavailable, "site check is unavailable", "site check "+name)
			}
			return &checkOutput[O]{CacheControl: "private, no-store", Body: out}, nil
		})
}

func checkConflict() error {
	return apperror.New(apperror.KindConflict, "site_check_changed", "refresh the site and merge preview")
}

func checkInvalid() error {
	return apperror.New(apperror.KindValidation, "invalid_site_check", "check the destination and selected fields")
}

func checkDigest(values ...any) string {
	b, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (r checkRoutes) authorize(ctx context.Context, input *checkInput[checkPermitInput]) (checkPermit, error) {
	in := input.Body
	var out checkPermit
	custom, err := edgerequest.ConfiguredHeaders(in.Headers)
	if err != nil {
		return out, checkInvalid()
	}
	page, err := r.repo.checkSites(ctx, &checkQuery{ID: in.ID})
	if err != nil {
		return out, err
	}
	if len(page.Sites) != 1 || page.Sites[0].Version != in.Version {
		return out, checkConflict()
	}
	current, err := edgerequest.NormalizeURL(in.URL)
	if err != nil || current != in.URL {
		return out, checkInvalid()
	}
	const prefix = "site-check:attempt:"
	binding := checkDigest(apikey.CurrentPrincipal(ctx).ClientID, in.ID, in.Version, in.Platform)
	original, err := edgerequest.NormalizeURL(page.Sites[0].URL)
	if err != nil {
		return out, checkInvalid()
	}
	upgradePrefix := "site-check:upgrade:" + binding + ":"
	var parentKey, expected string
	if in.HTTPSUpgrade {
		if in.HTTPFallback || uuid.Validate(in.Parent) != nil || !strings.HasPrefix(original, "http://") || !strings.HasPrefix(current, "https://") {
			return out, checkInvalid()
		}
		parentKey = upgradePrefix + in.Parent
		expected = fmt.Sprintf("%x", sha256.Sum256([]byte("http://"+strings.TrimPrefix(current, "https://"))))
	} else if in.HTTPFallback {
		// Only the original HTTPS address can grant a single HTTP retry.
		if uuid.Validate(in.Parent) != nil || !strings.HasPrefix(original, "https://") ||
			current != "http://"+strings.TrimPrefix(original, "https://") {
			return out, checkInvalid()
		}
		parentKey, expected = prefix+in.Parent, binding
	} else if in.Parent != "" || current != original {
		return out, checkInvalid()
	}
	if parentKey != "" && r.cache.Get(ctx, parentKey).Val() != expected {
		return out, checkConflict()
	}
	out.Attempt = uuid.NewString()
	upgradeKey := ""
	if in.Parent == "" && strings.HasPrefix(original, "http://") {
		upgradeKey = upgradePrefix + out.Attempt
	}
	endpoint, headers, err := r.signer.SignSiteCheck(ctx, r.cache, in.ID, in.Version, out.Attempt, in.Platform, current, upgradeKey, checkScope(ctx), true, custom)
	if err != nil {
		return out, err
	}
	// Only spend a fallback grant after checking cooldowns. Concurrent
	// signers must still win the one-use claim before returning credentials.
	if parentKey != "" && r.cache.GetDel(ctx, parentKey).Val() != expected {
		return out, checkConflict()
	}
	if in.Parent == "" && strings.HasPrefix(current, "https://") {
		if err = r.cache.Set(ctx, prefix+out.Attempt, binding, time.Minute).Err(); err != nil {
			return out, err
		}
	}
	if err = r.cache.Set(ctx, checkScope(ctx)+"owner:"+out.Attempt, in.Platform, 5*time.Minute).Err(); err != nil {
		return out, err
	}
	out.Endpoint, out.Token, out.Headers = endpoint.URL, endpoint.Token, map[string]string{}
	for key := range headers {
		out.Headers[key] = headers.Get(key)
	}
	return out, nil
}
