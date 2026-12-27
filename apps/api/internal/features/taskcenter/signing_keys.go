package taskcenter

import (
	"context"
	"errors"
	"time"

	"heyblog-api/internal/domain/proof"
	"heyblog-api/internal/platform/apperror"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type SigningKey struct {
	ID          string     `json:"id"`
	PublicKey   proof.JWK  `json:"public_key"`
	State       string     `json:"state"`
	CreatedAt   time.Time  `json:"created_at"`
	PublishedAt *time.Time `json:"published_at"`
	ActivatedAt *time.Time `json:"activated_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
}

func (s *Signing) Keys(ctx context.Context, public bool) ([]SigningKey, error) {
	rows, err := s.repository.db.Query(ctx, `SELECT id::text,public_key,state,created_at,published_at,activated_at,revoked_at FROM operations.signing_keys
 WHERE NOT $1 OR published_at IS NOT NULL ORDER BY created_at DESC,id DESC`, public)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []SigningKey{}
	for rows.Next() {
		var k SigningKey
		if err := rows.Scan(&k.ID, &k.PublicKey, &k.State, &k.CreatedAt, &k.PublishedAt, &k.ActivatedAt, &k.RevokedAt); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *Signing) selfTest(id string, encrypted []byte, public proof.JWK) error {
	key, err := s.unlock(id, encrypted, public)
	if err != nil {
		return err
	}
	now := s.repository.now()
	claims := proof.Claims{ID: uuid.NewString(), Method: "HEAD", URL: "https://self-test.invalid/", Purpose: "probe", Platform: proof.Cloudflare,
		IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Minute).Unix()}
	token, err := proof.Sign(key, id, claims)
	if err != nil {
		return signingUnavailable("signing_key_invalid")
	}
	_, err = proof.Verify(token, proof.Verification{Key: &key.PublicKey, KeyID: id, Expected: &claims, Now: now})
	if err != nil {
		return signingUnavailable("signing_key_invalid")
	}
	return nil
}

func (s *Signing) generate(ctx context.Context, tx pgx.Tx, actor string) (string, error) {
	if len(s.master) != 32 {
		return "", signingUnavailable("master_key_missing")
	}
	private, err := proof.GenerateKey()
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	ciphertext, err := proof.Encrypt(s.master, id, private)
	if err != nil {
		return "", err
	}
	public, err := proof.PublicKey(&private.PublicKey, id)
	if err != nil {
		return "", err
	}
	if err = s.selfTest(id, ciphertext, public); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO operations.signing_keys(id,public_key,encrypted_private_key,created_at) VALUES($1,$2,$3,$4)`, id, public, ciphertext, s.repository.now()); err != nil {
		return "", err
	}
	return id, signingEvent(ctx, tx, actor, id, "generated", nil)
}

func (s *Signing) transition(ctx context.Context, tx pgx.Tx, actor, id, action string) error {
	var state string
	var encrypted []byte
	var public proof.JWK
	if err := tx.QueryRow(ctx, `SELECT state,encrypted_private_key,public_key FROM operations.signing_keys WHERE id=$1 FOR UPDATE`, id).Scan(&state, &encrypted, &public); err != nil {
		return taskLookup(err)
	}
	now := s.repository.now()
	var details *SigningDetails
	switch action {
	case "publish":
		if state != "generated" {
			return conflict()
		}
		if err := s.selfTest(id, encrypted, public); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE operations.signing_keys SET state='published',published_at=$2 WHERE id=$1`, id, now); err != nil {
			return err
		}
	case "activate":
		if state != "published" {
			return conflict()
		}
		if err := s.selfTest(id, encrypted, public); err != nil {
			return err
		}
		var retired string
		err := tx.QueryRow(ctx, `UPDATE operations.signing_keys SET state='retired' WHERE state='active' RETURNING id::text`).Scan(&retired)
		if err != nil && !noRows(err) {
			return err
		}
		if retired != "" {
			details = &SigningDetails{RetiredID: retired}
		}
		if _, err := tx.Exec(ctx, `UPDATE operations.signing_keys SET state='active',activated_at=$2 WHERE id=$1`, id, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE operations.signing_policy SET initialized=true,suspended=false,rotation_error='',last_attempt_at=$1 WHERE id=1`, now); err != nil {
			return err
		}
	case "revoke":
		if state == "revoked" {
			return conflict()
		}
		if _, err := tx.Exec(ctx, `UPDATE operations.signing_keys SET state='revoked',revoked_at=$2 WHERE id=$1`, id, now); err != nil {
			return err
		}
		if state == "active" {
			if _, err := tx.Exec(ctx, `UPDATE operations.signing_policy SET suspended=true WHERE id=1`); err != nil {
				return err
			}
		}
	default:
		return invalid(errors.New("invalid key action"))
	}
	return signingEvent(ctx, tx, actor, id, action, details)
}

// Every state transition locks the policy first, matching sign's shared lock.
// No caller can observe a retired old key without the replacement being active.
func (s *Signing) Transition(ctx context.Context, actor, id, action string) error {
	return s.repository.transaction(ctx, func(tx pgx.Tx) error {
		if _, err := readSigningState(ctx, tx, " FOR UPDATE"); err != nil {
			return err
		}
		return s.transition(ctx, tx, actor, id, action)
	})
}

func (s *Signing) Generate(ctx context.Context, actor string) (string, error) {
	return s.issue(ctx, actor, false, false)
}

func (s *Signing) issue(ctx context.Context, actor string, publish, activate bool) (string, error) {
	var id string
	err := s.repository.transaction(ctx, func(tx pgx.Tx) error {
		if _, err := readSigningState(ctx, tx, " FOR UPDATE"); err != nil {
			return err
		}
		var err error
		id, err = s.generate(ctx, tx, actor)
		if err != nil || !publish {
			return err
		}
		if err = s.transition(ctx, tx, actor, id, "publish"); err != nil || !activate {
			return err
		}
		return s.transition(ctx, tx, actor, id, "activate")
	})
	return id, err
}

func nextRotation(activated time.Time, days int) *time.Time {
	if activated.IsZero() {
		return nil
	}
	due := activated.Add(time.Duration(days) * 24 * time.Hour)
	return &due
}

// Maintain is invoked independently of worker heartbeats. A restored, missing
// or explicitly revoked identity must never be silently replaced.
func (s *Signing) Maintain(ctx context.Context) error {
	if s.repository.restoreMaster {
		return nil
	}
	now := s.repository.now()
	return s.repository.transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM runtime_cache.signing_counters WHERE bucket < $1`, now.Add(-24*time.Hour).Truncate(time.Minute)); err != nil {
			return err
		}
		p, err := readSigningState(ctx, tx, " FOR UPDATE")
		if err != nil || !p.Enabled || p.Suspended {
			return err
		}
		if p.Initialized {
			k, err := s.active(ctx, tx)
			if err != nil {
				return rotationFailure(ctx, tx, "", now, err)
			}
			if due := nextRotation(k.activatedAt, p.RotationDays); due != nil && now.Before(*due) {
				return nil
			}
		}
		// Savepoint: a failed rotation leaves no partial key, but preserves a safe diagnostic.
		nested := NewSigning(s.repository.scoped(tx), s.master)
		if _, err := nested.issue(ctx, "", true, true); err != nil {
			return rotationFailure(ctx, tx, "", now, err)
		}
		return nil
	})
}

func rotationFailure(ctx context.Context, tx pgx.Tx, actor string, now time.Time, cause error) error {
	reason := "rotation_failed"
	var failure *apperror.Error
	if errors.As(cause, &failure) {
		switch failure.Code() {
		case "master_key_missing", "signing_key_invalid", "signing_key_missing":
			reason = failure.Code()
		default:
			return cause
		}
	}
	// Automatic failures with the same cause coalesce into one audit event.
	tag, err := tx.Exec(ctx, `UPDATE operations.signing_policy SET last_attempt_at=$1,rotation_error=$2
 WHERE id=1 AND ($3 OR rotation_error<>$2)`, now, reason, actor != "")
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return signingEvent(ctx, tx, actor, "", "rotation_failed", &SigningDetails{Reason: reason})
}
