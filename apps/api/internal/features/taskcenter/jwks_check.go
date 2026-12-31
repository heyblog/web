package taskcenter

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
)

type keySetCheck struct {
	URL       string     `json:"url"`
	ErrorKind string     `json:"error_kind,omitempty"`
	Available bool       `json:"available"`
	CheckedAt *time.Time `json:"checked_at"`
	ETag      string     `json:"etag"`
	Cache     string     `json:"cache"`
	KeyIDs    []string   `json:"key_ids"`
}

type edgeRefresh struct {
	KeyID       string    `json:"key_id"`
	RefreshedAt time.Time `json:"refreshed_at"`
	Cache       string    `json:"cache"`
	ETag        string    `json:"etag"`
}

func (r *Repository) keyClient() *http.Client {
	return &http.Client{Transport: r.edgeTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (r Routes) checkKeySet(ctx context.Context, path string, live bool) (keySetCheck, error) {
	check := keySetCheck{URL: r.PublicOrigin + path, KeyIDs: []string{}}
	current, err := r.Repository.keySet(ctx, path)
	if err != nil {
		return check, err
	}
	for _, k := range current.Keys {
		check.KeyIDs = append(check.KeyIDs, k.KeyID)
	}
	expected, err := current.response("")
	if err != nil {
		return check, err
	}
	check.ETag = expected.ETag
	check.Cache = expected.CacheControl
	if !live {
		return check, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	now := r.Repository.now()
	check.CheckedAt = &now
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, check.URL, nil)
	if err != nil {
		return check, err
	}
	req.Header.Set("Accept", keySetMedia)
	req.Header.Set("Cache-Control", "no-cache")
	check.ErrorKind = "unavailable"
	res, err := r.Repository.keyClient().Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			check.ErrorKind = "timeout"
		}
		return check, nil
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	check.Available = err == nil && res.StatusCode == 200 && res.Header.Get("Content-Type") == keySetMedia &&
		res.Header.Get("ETag") == expected.ETag && res.Header.Get("Cache-Control") == expected.CacheControl && bytes.Equal(body, expected.Body)
	if check.Available {
		check.ErrorKind = ""
	} else if ctx.Err() == context.DeadlineExceeded {
		check.ErrorKind = "timeout"
	} else if res.StatusCode < 500 {
		check.ErrorKind = "rejected"
	}
	return check, nil
}

type keyCheckInput struct {
	Live bool `query:"live"`
}

func registerKeyCheck(api huma.API, r Routes) {
	httpapi.RegisterWeb(api, r.operation("edge-key-status", "GET", "tasks/edge/jwks"), func(ctx context.Context, in *keyCheckInput) (*output[[]keySetCheck], error) {
		if _, err := r.authorize(ctx, true); err != nil {
			return nil, err
		}
		checks := make([]keySetCheck, 0, 2)
		for _, path := range []string{proofPath, edgePath} {
			check, err := r.checkKeySet(ctx, path, in.Live)
			if err != nil {
				return nil, err
			}
			checks = append(checks, check)
		}
		return response(checks, nil)
	})
}
