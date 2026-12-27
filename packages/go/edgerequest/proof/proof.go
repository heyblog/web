// Package proof implements request-bound ES256 proofs independently of key storage.
package proof

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"time"

	"heyblog.local/edgerequest"
)

type Platform = edgerequest.Provider

const MaxTokenBytes = 8192

const (
	Cloudflare Platform = "CF"
	EdgeOne    Platform = "EO"
)

var (
	ErrInvalid = errors.New("invalid request proof")
	ErrExpired = errors.New("request proof expired")
	ErrRevoked = errors.New("request proof key revoked")
	ErrMissing = errors.New("request proof missing")
)

type Claims struct {
	Purpose   string   `json:"purpose"`
	Method    string   `json:"method"`
	URL       string   `json:"url"`
	Platform  Platform `json:"platform"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
	ID        string   `json:"jti"`
	Nonce     string   `json:"nonce,omitempty"`
}
type Header struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
	KeyID     string `json:"kid"`
}
type JWK struct {
	KeyType   string `json:"kty"`
	Curve     string `json:"crv"`
	X         string `json:"x"`
	Y         string `json:"y"`
	KeyID     string `json:"kid"`
	Algorithm string `json:"alg"`
	Use       string `json:"use"`
}
type Verification struct {
	Key     *ecdsa.PublicKey
	KeyID   string
	Revoked bool
	Now     time.Time
	// Expected binds a proof to an observed request. Nil only for public inspection.
	Expected *Claims
}

func PublicKey(key *ecdsa.PublicKey, keyID string) (JWK, error) {
	if key == nil || key.Curve != elliptic.P256() || keyID == "" {
		return JWK{}, ErrInvalid
	}
	encoded, err := key.Bytes()
	if err != nil {
		return JWK{}, err
	}
	return JWK{KeyType: "EC", Curve: "P-256", X: base64.RawURLEncoding.EncodeToString(encoded[1:33]), Y: base64.RawURLEncoding.EncodeToString(encoded[33:]), KeyID: keyID, Algorithm: "ES256", Use: "sig"}, nil
}
func Inspect(token string) (Header, Claims, error) {
	var header Header
	var claims Claims
	if token == "" {
		return header, claims, ErrMissing
	}
	if len(token) > MaxTokenBytes || strings.ContainsAny(token, "\r\n") {
		return header, claims, ErrInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return header, claims, ErrInvalid
	}
	h, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil {
		return header, claims, ErrInvalid
	}
	p, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return header, claims, ErrInvalid
	}
	if json.Unmarshal(h, &header, json.RejectUnknownMembers(true)) != nil || json.Unmarshal(p, &claims, json.RejectUnknownMembers(true)) != nil || header.Algorithm != "ES256" || header.Type != "JWT" || header.KeyID == "" || !claims.Valid() {
		return header, claims, ErrInvalid
	}
	return header, claims, nil
}
func Verify(token string, verification Verification) (Claims, error) {
	header, claims, err := Inspect(token)
	if err != nil {
		return Claims{}, err
	}
	return verifySignature(token, header, claims, verification)
}

func verifySignature(token string, header Header, claims Claims, verification Verification) (Claims, error) {
	key := verification.Key
	if key == nil || key.Curve != elliptic.P256() || header.KeyID != verification.KeyID {
		return Claims{}, ErrInvalid
	}
	parts := strings.Split(token, ".")
	signature, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		return Claims{}, ErrInvalid
	}
	hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, hash[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		return Claims{}, ErrInvalid
	}
	if expected := verification.Expected; expected != nil && (claims.Method != expected.Method || claims.URL != expected.URL || claims.Platform != expected.Platform || claims.Purpose != expected.Purpose || (expected.ID != "" && claims.ID != expected.ID) || (expected.Nonce != "" && claims.Nonce != expected.Nonce)) {
		return Claims{}, ErrInvalid
	}
	if verification.Revoked {
		return claims, ErrRevoked
	}
	if claims.IssuedAt > verification.Now.Unix() {
		return claims, ErrInvalid
	}
	if claims.ExpiresAt <= verification.Now.Unix() {
		return claims, ErrExpired
	}
	return claims, nil
}
func (c Claims) Valid() bool {
	switch c.Purpose {
	case "monitor", "rss", "verification", "probe":
	default:
		return false
	}
	return (c.Method == "GET" || c.Method == "HEAD") && (c.Platform == Cloudflare || c.Platform == EdgeOne) && c.URL != "" && c.ID != "" && len(c.Nonce) <= 256 && c.IssuedAt > 0 && c.ExpiresAt > c.IssuedAt && c.ExpiresAt-c.IssuedAt >= 60 && c.ExpiresAt-c.IssuedAt <= 300
}

var uuid = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ParsePublicKey accepts only public ES256 signing keys with canonical P-256 coordinates.
func ParsePublicKey(jwk JWK) (*ecdsa.PublicKey, error) {
	if jwk.KeyType != "EC" || jwk.Algorithm != "ES256" || jwk.Curve != "P-256" || jwk.Use != "sig" ||
		!uuid.MatchString(jwk.KeyID) || len(jwk.X) != 43 || len(jwk.Y) != 43 {
		return nil, ErrInvalid
	}
	encoding := base64.RawURLEncoding.Strict()
	x, xerr := encoding.DecodeString(jwk.X)
	y, yerr := encoding.DecodeString(jwk.Y)
	if xerr != nil || yerr != nil || len(x) != 32 || len(y) != 32 {
		return nil, ErrInvalid
	}
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
	if err != nil {
		return nil, ErrInvalid
	}
	return key, nil
}
