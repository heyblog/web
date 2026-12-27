package proof

import (
	"context"
	"crypto/ecdsa"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"heyblog.local/edgerequest"
)

const (
	JWKSPath = "/.well-known/heyblog-proof-jwks.json"
	ttl      = 5 * time.Minute
	maxAge   = ttl + time.Minute
	maxBytes = 64 << 10
)

var (
	ErrUnknownKey  = errors.New("unknown_kid")
	ErrUnavailable = errors.New("unavailable")
	ErrMismatch    = errors.New("mismatch")
	ErrReplay      = errors.New("replay")
)

// Request is the observed request and optional server-issued challenge.
type Request struct {
	Purpose, Method, URL string
	Platform             Platform
	Nonce                string
}

// Consume atomically marks the token ID and optional nonce used until exp (Unix seconds).
// Return false for a replay or invalid challenge, and an error for a storage failure.
type Consume func(ctx context.Context, jti string, exp int64, nonce string) (bool, error)

type snapshot struct {
	keys      map[string]*ecdsa.PublicKey
	refreshed time.Time
	etag      string
}

// Verifier is safe for concurrent use. Use one instance per trusted API origin.
type Verifier struct {
	endpoint string
	client   http.Client
	consume  Consume
	now      func() time.Time

	mu      sync.Mutex
	current snapshot
	pending chan struct{}
}

// NewVerifier pins the proof endpoint. A nil consume callback omits single-use enforcement.
func NewVerifier(endpoint string, consume Consume) (*Verifier, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || endpoint != "https://"+u.Host+JWKSPath {
		return nil, ErrInvalid
	}
	return &Verifier{endpoint: endpoint, consume: consume, now: time.Now, client: http.Client{
		Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Verify checks a site proof against the request. It never returns claims on failure.
func (v *Verifier) Verify(ctx context.Context, token string, expected Request) (Claims, error) {
	header, claims, err := Inspect(token)
	if err != nil {
		return Claims{}, err
	}
	if !uuid.MatchString(header.KeyID) || !uuid.MatchString(claims.ID) || claims.IssuedAt > v.now().Unix() {
		return Claims{}, ErrInvalid
	}
	key, err := v.lookup(ctx, header.KeyID)
	if err != nil {
		return Claims{}, err
	}
	if _, err := verifySignature(token, header, claims, Verification{Key: key, KeyID: header.KeyID, Now: v.now()}); err != nil {
		return Claims{}, err
	}
	normalized, err := edgerequest.NormalizeURL(expected.URL)
	if err != nil || strings.Contains(expected.URL, "#") || claims.URL != normalized || claims.Method != expected.Method || claims.Platform != expected.Platform || claims.Purpose != expected.Purpose ||
		(expected.Nonce != "" && expected.Nonce != claims.Nonce) {
		return Claims{}, ErrMismatch
	}
	if v.consume != nil {
		ok, err := v.consume(ctx, claims.ID, claims.ExpiresAt, claims.Nonce)
		if err != nil {
			return Claims{}, ErrUnavailable
		}
		if !ok {
			return Claims{}, ErrReplay
		}
	}
	if ctx.Err() != nil {
		return Claims{}, ErrUnavailable
	}
	if claims.ExpiresAt <= v.now().Unix() {
		return Claims{}, ErrExpired
	}
	return claims, nil
}

func (v *Verifier) lookup(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	v.mu.Lock()
	current := v.current
	if key := current.keys[kid]; key != nil && v.now().Sub(current.refreshed) < ttl {
		v.mu.Unlock()
		return key, nil
	}
	if pending := v.pending; pending != nil {
		v.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ErrUnavailable
		case <-pending:
		}
		v.mu.Lock()
		current = v.current
		v.mu.Unlock()
	} else {
		v.pending = make(chan struct{})
		v.mu.Unlock()
		next, ok := v.fetch(ctx, current)
		v.mu.Lock()
		if ok {
			v.current = next
			current = next
		}
		close(v.pending)
		v.pending = nil
		v.mu.Unlock()
	}
	if ctx.Err() != nil || current.keys == nil || v.now().Sub(current.refreshed) >= maxAge {
		return nil, ErrUnavailable
	}
	key := current.keys[kid]
	if key == nil {
		return nil, ErrUnknownKey
	}
	return key, nil
}

func (v *Verifier) fetch(ctx context.Context, current snapshot) (snapshot, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.endpoint, nil)
	if err != nil {
		return snapshot{}, false
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Accept", "application/jwk-set+json")
	if current.etag != "" {
		req.Header.Set("If-None-Match", current.etag)
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return snapshot{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	etag := resp.Header.Get("ETag")
	if resp.StatusCode == http.StatusNotModified && current.etag != "" && (etag == "" || etag == current.etag) {
		current.refreshed = v.now()
		return current, true
	}
	if resp.StatusCode != http.StatusOK || len(etag) > 256 {
		return snapshot{}, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(body) > maxBytes {
		return snapshot{}, false
	}
	var set struct {
		Keys []JWK `json:"keys"`
	}
	if json.Unmarshal(body, &set, json.RejectUnknownMembers(true)) != nil || set.Keys == nil || len(set.Keys) > 256 {
		return snapshot{}, false
	}
	keys := make(map[string]*ecdsa.PublicKey, len(set.Keys))
	for _, jwk := range set.Keys {
		key, err := ParsePublicKey(jwk)
		if err != nil || keys[jwk.KeyID] != nil {
			return snapshot{}, false
		}
		keys[jwk.KeyID] = key
	}
	return snapshot{keys: keys, etag: etag, refreshed: v.now()}, true
}
