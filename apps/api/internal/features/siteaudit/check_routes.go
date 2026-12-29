package siteaudit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	SignSiteCheck(context.Context, string, string, string) (edgerequest.Endpoint, http.Header, error)
}

type checkRoutes struct {
	repo   *Repository
	signer CheckSigner
	cache  *redis.Client
	auth   apikey.Authenticator
}

type checkPermitInput struct {
	ID           string `json:"id" format:"uuid"`
	Version      string `json:"version"`
	Platform     string `json:"platform" enum:"CF,EO"`
	Method       string `json:"method" enum:"GET"`
	URL          string `json:"url" maxLength:"8192"`
	Parent       string `json:"parent,omitempty"`
	HTTPFallback bool   `json:"httpFallback,omitempty"`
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
	registerCheck(api, r, "GET", "sites", repo.checkSites)
	registerCheck(api, r, "GET", "history", repo.checkHistory)
	registerCheck(api, r, "POST", "authorize", r.authorize)
	registerCheck(api, r, "POST", "preview", repo.previewCheck)
	registerCheck(api, r, "POST", "apply", repo.applyCheck)
}

func registerCheck[I, O any](api huma.API, r checkRoutes, method, name string, fn func(context.Context, *I) (O, error)) {
	scope := apikey.ScopeSiteCheckRead
	if name == "apply" {
		scope = apikey.ScopeSiteCheckWrite
	}
	httpapi.Register(api, huma.Operation{
		Method: method, Path: "/api/internal/v1/site-checks/" + name,
		OperationID: "site-check-" + name, Tags: []string{"site checks"},
		Errors:   []int{400, 401, 403, 409, 422, 429, 503},
		Security: []map[string][]string{{"apiBearer": {string(scope)}}},
		Middlewares: huma.Middlewares{
			apikey.HumaAuthorization(r.auth, apikey.AccessPolicy{Audiences: []apikey.Audience{apikey.AudienceInternal}, Scope: scope}),
			httpapi.HumaRateLimit(ratelimit.New(r.cache), ratelimit.Policy{Name: "site_check_" + name, Capacity: 100, RefillTokens: 50, RefillInterval: time.Second}),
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

// A short-lived grant can advance once. Retain only binding and URL hashes.
type checkGrant struct {
	Binding string
	Seen    []string
}

func (r checkRoutes) authorize(ctx context.Context, input *checkInput[checkPermitInput]) (checkPermit, error) {
	in := input.Body
	var out checkPermit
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
	grant := checkGrant{Binding: binding}
	if in.Parent == "" {
		original, err := edgerequest.NormalizeURL(page.Sites[0].URL)
		if err != nil || original != current || in.HTTPFallback {
			return out, checkInvalid()
		}
	} else {
		if uuid.Validate(in.Parent) != nil {
			return out, checkInvalid()
		}
		prior, e := r.cache.GetDel(ctx, prefix+in.Parent).Bytes()
		if e != nil || json.Unmarshal(prior, &grant) != nil || grant.Binding != binding || len(grant.Seen) == 0 {
			return out, checkConflict()
		}
		if in.HTTPFallback {
			// Only a first-hop HTTPS attempt may start a fresh HTTP chain.
			// The consumed parent binds the client, site version and platform.
			original, err := edgerequest.NormalizeURL(page.Sites[0].URL)
			if err != nil || !strings.HasPrefix(original, "https://") || len(grant.Seen) != 1 ||
				grant.Seen[0] != checkDigest(original) || current != "http://"+strings.TrimPrefix(original, "https://") {
				return out, checkInvalid()
			}
			grant.Seen = nil
		}
	}
	digest := checkDigest(current)
	if len(grant.Seen) >= 4 || slices.Contains(grant.Seen, digest) {
		return out, checkInvalid()
	}
	grant.Seen = append(grant.Seen, digest)
	encoded, err := json.Marshal(grant)
	if err != nil {
		return out, err
	}
	out.Attempt = uuid.NewString()
	endpoint, headers, err := r.signer.SignSiteCheck(ctx, out.Attempt, in.Platform, current)
	if err != nil {
		return out, err
	}
	if err = r.cache.Set(ctx, prefix+out.Attempt, encoded, time.Minute).Err(); err != nil {
		return out, err
	}
	out.Endpoint, out.Token, out.Headers = endpoint.URL, endpoint.Token, map[string]string{}
	for key := range headers {
		out.Headers[key] = headers.Get(key)
	}
	return out, nil
}
