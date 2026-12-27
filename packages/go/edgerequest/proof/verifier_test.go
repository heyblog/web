package proof

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const kid = "019f033c-2111-7000-9000-000000000001"
const nextID = "019f033c-2111-7000-9000-000000000002"

func testKey(t *testing.T, id string) (*ecdsa.PrivateKey, JWK) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	jwk, err := PublicKey(&key.PublicKey, id)
	require.NoError(t, err)
	return key, jwk
}

func sign(t *testing.T, key *ecdsa.PrivateKey, h Header, c Claims) string {
	t.Helper()
	encode := func(value any) string {
		b, err := json.Marshal(value)
		require.NoError(t, err)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	raw := encode(h) + "." + encode(c)
	digest := sha256.Sum256([]byte(raw))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	require.NoError(t, err)
	b := make([]byte, 64)
	r.FillBytes(b[:32])
	s.FillBytes(b[32:])
	return raw + "." + base64.RawURLEncoding.EncodeToString(b)
}

func verifier(t *testing.T, handler http.HandlerFunc, consume Consume) *Verifier {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	v, err := NewVerifier(server.URL+JWKSPath, consume)
	require.NoError(t, err)
	v.client.Transport = server.Client().Transport
	return v
}

func TestObservedProof(t *testing.T) {
	private, jwk := testKey(t, kid)
	used := map[string]bool{}
	now := time.Now().Unix()
	consume := func(_ context.Context, id string, exp int64, nonce string) (bool, error) {
		require.Equal(t, nextID, id)
		require.Equal(t, now+60, exp)
		require.Equal(t, "challenge", nonce)
		if used[id] {
			return false, nil
		}
		used[id] = true
		return true, nil
	}
	v := verifier(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != JWKSPath || r.Method != "GET" {
			t.Error("wrong JWKS request")
		}
		_ = json.NewEncoder(w).Encode(map[string][]JWK{"keys": {jwk}})
	}, consume)
	h := Header{"ES256", "JWT", kid}
	c := Claims{Method: "GET", URL: "https://example.test/?a=b+c&x=%2F", Purpose: "monitor", Platform: Cloudflare, IssuedAt: now, ExpiresAt: now + 60, ID: nextID, Nonce: "challenge"}
	token := sign(t, private, h, c)
	expected := Request{Purpose: "monitor", Method: "GET", Platform: Cloudflare, URL: "https://EXAMPLE.test:443/?a=b+c&x=%2F", Nonce: "challenge"}
	check := func(token string, req Request, want error) {
		t.Helper()
		got, err := v.Verify(t.Context(), token, req)
		require.ErrorIs(t, err, want)
		if want == nil {
			require.Equal(t, c, got)
		} else {
			require.Empty(t, got)
		}
	}
	for _, change := range []func(*Request){
		func(r *Request) { r.Method = "HEAD" }, func(r *Request) { r.URL = "https://example.test/" },
		func(r *Request) { r.Purpose = "probe" }, func(r *Request) { r.Platform = EdgeOne }, func(r *Request) { r.Nonce = "wrong" },
	} {
		req := expected
		change(&req)
		check(token, req, ErrMismatch)
	}
	check("", expected, ErrMissing)
	check(sign(t, private, Header{"ES256", "edge+jwt", kid}, c), expected, ErrInvalid)
	check(sign(t, private, Header{"ES256", "JWT", nextID}, c), expected, ErrUnknownKey)
	other, _ := testKey(t, nextID)
	check(sign(t, other, h, c), expected, ErrInvalid)
	expired := c
	expired.IssuedAt = now - 60
	expired.ExpiresAt = now
	check(sign(t, private, h, expired), expected, ErrExpired)
	check(token, expected, nil)
	check(token, expected, ErrReplay)
	v.consume = func(context.Context, string, int64, string) (bool, error) { return false, errors.New("offline") }
	check(token, expected, ErrUnavailable)
}

func TestCache(t *testing.T) {
	_, first := testKey(t, kid)
	_, second := testKey(t, nextID)
	var calls atomic.Int32
	v := verifier(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n > 1 && r.Header.Get("If-None-Match") != `"v1"` {
			t.Error("missing etag")
		}
		w.Header().Set("ETag", `"v1"`)
		switch n {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string][]JWK{"keys": {first}})
		case 2:
			w.WriteHeader(http.StatusNotModified)
		case 3:
			_ = json.NewEncoder(w).Encode(map[string][]JWK{"keys": {first, second}})
		case 6:
			_, _ = w.Write([]byte(`{"keys":[]}`))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}, nil)
	now := time.Now()
	v.now = func() time.Time { return now }
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if _, err := v.lookup(t.Context(), kid); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	require.EqualValues(t, 1, calls.Load())
	check := func(id string, want error) {
		t.Helper()
		_, err := v.lookup(t.Context(), id)
		require.ErrorIs(t, err, want)
	}
	now = now.Add(5 * time.Minute)
	check(kid, nil)
	require.EqualValues(t, 2, calls.Load())
	check(nextID, nil)
	check(kid, nil)
	require.EqualValues(t, 3, calls.Load())
	now = now.Add(6*time.Minute - time.Second)
	check(kid, nil)
	now = now.Add(time.Second)
	check(kid, ErrUnavailable)
	check(kid, ErrUnknownKey)
	require.EqualValues(t, 6, calls.Load())
}

func TestRejectUntrustedSourcesAndInvalidKeys(t *testing.T) {
	for _, endpoint := range []string{"http://api.test" + JWKSPath, "https://user@api.test" + JWKSPath, "https://api.test" + JWKSPath + "?", "https://api.test/.well-known/heyblog-edge-jwks.json"} {
		_, err := NewVerifier(endpoint, nil)
		require.ErrorIs(t, err, ErrInvalid)
	}
	_, key := testKey(t, kid)
	for _, change := range []func(*JWK){
		func(k *JWK) { k.Curve = "P-384" }, func(k *JWK) { k.Algorithm = "RS256" }, func(k *JWK) { k.Use = "enc" },
		func(k *JWK) { k.KeyID = "" }, func(k *JWK) { k.KeyType = "RSA" }, func(k *JWK) { k.X = k.X[:42] + "B" },
		func(k *JWK) { k.Y = k.Y[:42] }, func(k *JWK) { k.Y = strings.Repeat("A", 43) },
	} {
		bad := key
		change(&bad)
		_, err := ParsePublicKey(bad)
		require.ErrorIs(t, err, ErrInvalid)
	}
	var calls atomic.Int32
	v := verifier(t, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			http.Redirect(w, r, "/other", http.StatusFound)
		case 2:
			_ = json.NewEncoder(w).Encode(map[string][]JWK{"keys": {key, key}})
		case 3:
			_, _ = w.Write([]byte(strings.Repeat(" ", maxBytes) + `{"keys":[]}`))
		case 4:
			_, _ = w.Write([]byte(`{"keys":[{"d":"private"}]}`))
		}
	}, nil)
	for range 4 {
		_, err := v.lookup(t.Context(), kid)
		require.ErrorIs(t, err, ErrUnavailable)
	}
	require.EqualValues(t, 4, calls.Load())
}

func TestSharedSiteVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/site.json")
	require.NoError(t, err)
	var data struct {
		Key   JWK
		Token []string
		Now   int64
		Cases []struct {
			Name, Want string
			After      int64
			Request    Request
		}
	}
	require.NoError(t, json.Unmarshal(raw, &data))
	require.NotEmpty(t, data.Cases)
	results := map[string]error{"ok": nil, "mismatch": ErrMismatch, "unknown_kid": ErrUnknownKey, "expired": ErrExpired, "unavailable": ErrUnavailable, "replay": ErrReplay}
	for _, c := range data.Cases {
		t.Run(c.Name, func(t *testing.T) {
			v := verifier(t, func(w http.ResponseWriter, _ *http.Request) {
				keys := []JWK{data.Key}
				if c.Name == "revoked" {
					keys = []JWK{}
				}
				_ = json.NewEncoder(w).Encode(map[string][]JWK{"keys": keys})
			}, func(context.Context, string, int64, string) (bool, error) {
				if c.Name == "offline" {
					return false, errors.New("offline")
				}
				return c.Name != "replay", nil
			})
			v.now = func() time.Time { return time.Unix(data.Now+c.After, 0) }
			_, err := v.Verify(t.Context(), strings.Join(data.Token, "."), c.Request)
			require.Contains(t, results, c.Want)
			require.ErrorIs(t, err, results[c.Want])
		})
	}
}

func TestIndependentSiteVerifiers(t *testing.T) {
	private, key := testKey(t, kid)
	now := time.Now().Unix()
	req := Request{Purpose: "monitor", Platform: Cloudflare, Method: "GET", URL: "https://example.test/"}
	token := sign(t, private, Header{"ES256", "JWT", kid}, Claims{Purpose: req.Purpose, Platform: req.Platform, Method: req.Method, URL: req.URL, IssuedAt: now, ExpiresAt: now + 60, ID: nextID})
	var used atomic.Bool
	var wg sync.WaitGroup
	errorsSeen := make(chan error, 2)
	for range 2 {
		v := verifier(t, func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string][]JWK{"keys": {key}})
		}, func(context.Context, string, int64, string) (bool, error) { return !used.Swap(true), nil })
		wg.Go(func() { _, err := v.Verify(t.Context(), token, req); errorsSeen <- err })
	}
	wg.Wait()
	require.ElementsMatch(t, []error{nil, ErrReplay}, []error{<-errorsSeen, <-errorsSeen})
}
