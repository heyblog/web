// Package proof owns API signing and encrypted key storage.
package proof

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"

	shared "heyblog.local/edgerequest/proof"
)

type Platform = shared.Platform
type Claims = shared.Claims
type Header = shared.Header
type JWK = shared.JWK
type Verification = shared.Verification

const (
	Cloudflare = shared.Cloudflare
	EdgeOne    = shared.EdgeOne
)

var (
	ErrInvalid   = shared.ErrInvalid
	ErrOversized = fmt.Errorf("%w: size limit exceeded", ErrInvalid)
	ErrExpired   = shared.ErrExpired
	ErrRevoked   = shared.ErrRevoked
	ErrMissing   = shared.ErrMissing
)

func PublicKey(key *ecdsa.PublicKey, keyID string) (JWK, error) { return shared.PublicKey(key, keyID) }
func Inspect(token string) (Header, Claims, error)              { return shared.Inspect(token) }
func Verify(token string, v Verification) (Claims, error)       { return shared.Verify(token, v) }

func GenerateKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }
func Sign(key *ecdsa.PrivateKey, keyID string, claims Claims) (string, error) {
	if key == nil || key.Curve != elliptic.P256() || keyID == "" || !claims.Valid() {
		return "", ErrInvalid
	}
	header, err := json.Marshal(Header{Algorithm: "ES256", Type: "JWT", KeyID: keyID})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	// ES256 contributes one separator and 86 unpadded base64url characters.
	// Reject before signing so callers cannot authorize unusable proofs.
	if len(input)+1+86 > shared.MaxTokenBytes {
		return "", ErrOversized
	}
	hash := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, hash[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}
