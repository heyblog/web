package taskcenter

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"heyblog-api/internal/domain/proof"

	"github.com/google/uuid"
)

type ProofCheck struct {
	Status   string        `json:"status"`
	Claims   *proof.Claims `json:"claims,omitempty"`
	Binding  string        `json:"binding"`
	KeyID    string        `json:"key_id,omitempty"`
	KeyState string        `json:"key_state,omitempty"`
	Expired  bool          `json:"expired"`
}

// Accept a token, a header line or a complete quoted UA in an access log.
// Reject ambiguous logs instead of silently checking an unrelated request.
func proofValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 16384 {
		return "invalid"
	}
	const name = "X-HeyBlog-Proof:"
	if len(value) >= len(name) && strings.EqualFold(value[:len(name)], name) {
		return strings.TrimSpace(value[len(name):])
	}
	if _, tail, ok := strings.Cut(value, "HeyBlog-Proof/"); ok {
		if strings.Contains(tail, "HeyBlog-Proof/") {
			return "invalid"
		}
		if end := strings.IndexAny(tail, " \r\n\t\"'"); end >= 0 {
			tail = tail[:end]
		}
		return tail
	}
	return value
}

func (s *Signing) Verify(ctx context.Context, value string) (ProofCheck, error) {
	token := proofValue(value)
	invalid := ProofCheck{Status: "invalid", Binding: "unbound"}
	header, _, err := proof.Inspect(token)
	if errors.Is(err, proof.ErrMissing) {
		return ProofCheck{Status: "missing", Binding: "unbound"}, nil
	}
	if err != nil {
		return invalid, nil
	}
	id, err := uuid.Parse(header.KeyID)
	if err != nil || id.String() != header.KeyID {
		return invalid, nil
	}
	var key proof.JWK
	var state string
	err = s.repository.db.QueryRow(ctx, `SELECT public_key,state FROM operations.signing_keys
 WHERE id=$1 AND published_at IS NOT NULL AND activated_at IS NOT NULL AND state IN ('active','retired','revoked')`, header.KeyID).Scan(&key, &state)
	if noRows(err) {
		return invalid, nil
	}
	if err != nil {
		return ProofCheck{}, err
	}
	x, xerr := base64.RawURLEncoding.DecodeString(key.X)
	y, yerr := base64.RawURLEncoding.DecodeString(key.Y)
	if xerr != nil || yerr != nil || len(x) != 32 || len(y) != 32 {
		return invalid, nil
	}
	public, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
	if err != nil {
		return invalid, nil
	}
	expected, err := proof.PublicKey(public, header.KeyID)
	if err != nil || expected != key {
		return invalid, nil
	}
	now := s.repository.now()
	claims, err := proof.Verify(token, proof.Verification{Key: public, KeyID: header.KeyID, Revoked: state == "revoked", Now: now})
	status := "valid"
	switch {
	case errors.Is(err, proof.ErrExpired):
		status = "expired"
	case errors.Is(err, proof.ErrRevoked):
		status = "revoked"
	case err != nil:
		return invalid, nil
	}
	return ProofCheck{Status: status, Claims: &claims, Binding: "unbound", KeyID: header.KeyID, KeyState: state, Expired: claims.ExpiresAt <= now.Unix()}, nil
}

type PublishedKey struct {
	proof.JWK
	State       string     `json:"state"`
	PublishedAt *time.Time `json:"published_at"`
	ActivatedAt *time.Time `json:"activated_at"`
}

type PublicKeySet struct {
	Keys           []PublishedKey `json:"keys"`
	NextRotationAt *time.Time     `json:"next_rotation_at"`
}

func (s *Signing) JWKS(ctx context.Context) (PublicKeySet, error) {
	set := PublicKeySet{Keys: []PublishedKey{}}
	policy, err := s.Policy(ctx)
	if err != nil {
		return set, err
	}
	keys, err := s.Keys(ctx, true)
	if err != nil {
		return set, err
	}
	for _, key := range keys {
		if key.State == "revoked" {
			continue
		}
		set.Keys = append(set.Keys, PublishedKey{JWK: key.PublicKey, State: key.State, PublishedAt: key.PublishedAt, ActivatedAt: key.ActivatedAt})
		if key.State == "active" && key.ActivatedAt != nil {
			set.NextRotationAt = nextRotation(*key.ActivatedAt, policy.RotationDays)
		}
	}
	return set, nil
}
