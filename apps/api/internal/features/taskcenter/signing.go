package taskcenter

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"heyblog-api/internal/domain/proof"
	"heyblog-api/internal/platform/apperror"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"heyblog.local/edgerequest"
)

type Signing struct {
	repository *Repository
	master     []byte
}

func NewSigning(r *Repository, master []byte) *Signing {
	return &Signing{repository: r, master: master}
}

type signingRequest struct {
	Platform                 proof.Platform
	Method, URL, ID, Purpose string
	Headers                  http.Header
	IssuedAt                 time.Time
}

func (s *Signing) userAgent(purpose string, platform proof.Platform, token string) string {
	return fmt.Sprintf("HeyBlogBot/1.0 (purpose=%s; edge=%s; +%s/request-signing) HeyBlog-Proof/%s", purpose, platform, s.repository.webBaseURL, token)
}

func maskedUserAgent(headers http.Header) string {
	prefix, _, ok := strings.Cut(headers.Get("User-Agent"), " HeyBlog-Proof/")
	if !ok {
		return ""
	}
	return prefix + " HeyBlog-Proof/<redacted>"
}

func signingUnavailable(code string) error {
	return apperror.New(apperror.KindConflict, code, "request signing is not ready")
}

type signingState struct {
	Policy
	Initialized, Suspended bool
	RotationError          string
	LastAttemptAt          *time.Time
}

func readSigningState(ctx context.Context, db taskDatabase, lock string) (signingState, error) {
	var p signingState
	const query = `SELECT enabled,rotation_days,ttl_seconds,revision,initialized,suspended,rotation_error,last_attempt_at
		FROM operations.signing_policy WHERE id=1`
	statement := query
	switch lock {
	case " FOR SHARE":
		statement = query + " FOR SHARE"
	case " FOR UPDATE":
		statement = query + " FOR UPDATE"
	}
	err := db.QueryRow(ctx, statement).Scan(&p.Enabled, &p.RotationDays, &p.TTLSeconds, &p.Revision, &p.Initialized, &p.Suspended, &p.RotationError, &p.LastAttemptAt)
	return p, err
}

type activeKey struct {
	id          string
	key         *ecdsa.PrivateKey
	activatedAt time.Time
}

func (s *Signing) unlock(id string, encrypted []byte, public proof.JWK) (*ecdsa.PrivateKey, error) {
	if len(s.master) != 32 {
		return nil, signingUnavailable("master_key_missing")
	}
	key, err := proof.Decrypt(s.master, id, encrypted)
	if err != nil {
		return nil, signingUnavailable("signing_key_invalid")
	}
	expected, err := proof.PublicKey(&key.PublicKey, id)
	if err != nil || expected != public {
		return nil, signingUnavailable("signing_key_invalid")
	}
	return key, nil
}

func (s *Signing) active(ctx context.Context, db taskDatabase) (activeKey, error) {
	var k activeKey
	var public proof.JWK
	var encrypted []byte
	err := db.QueryRow(ctx, `SELECT id::text,encrypted_private_key,public_key,activated_at FROM operations.signing_keys
 WHERE state='active' AND activated_at IS NOT NULL AND published_at IS NOT NULL`).Scan(&k.id, &encrypted, &public, &k.activatedAt)
	if noRows(err) {
		return k, signingUnavailable("signing_key_missing")
	}
	if err != nil {
		return k, err
	}
	k.key, err = s.unlock(k.id, encrypted, public)
	return k, err
}

func (s *Signing) check(ctx context.Context, db taskDatabase, p signingState) (activeKey, []string, error) {
	if s.repository.restoreMaster {
		return activeKey{}, []string{"master_key_restore"}, nil
	}
	if len(s.master) != 32 {
		return activeKey{}, []string{"master_key_missing"}, nil
	}
	reasons := []string{}
	if !p.Enabled {
		reasons = append(reasons, "signing_disabled")
	}
	if p.Suspended {
		return activeKey{}, append(reasons, "signing_revoked"), nil
	}
	k, err := s.active(ctx, db)
	var failure *apperror.Error
	if errors.As(err, &failure) {
		if failure.Code() != "master_key_missing" {
			reasons = append(reasons, failure.Code())
		}
		return k, reasons, nil
	}
	return k, reasons, err
}

func (s *Signing) Readiness(ctx context.Context) ([]string, error) {
	p, err := readSigningState(ctx, s.repository.db, "")
	if err != nil {
		return nil, err
	}
	_, reasons, err := s.check(ctx, s.repository.db, p)
	return reasons, err
}

func (s *Signing) sign(ctx context.Context, tx pgx.Tx, in signingRequest) (http.Header, string, int, error) {
	p, err := readSigningState(ctx, tx, " FOR SHARE")
	if err != nil {
		return nil, "", 0, err
	}
	k, reasons, err := s.check(ctx, tx, p)
	if err != nil {
		return nil, "", 0, err
	}
	if len(reasons) > 0 {
		return nil, "", 0, &edgerequest.Error{Kind: edgerequest.Signature, Cause: signingUnavailable(reasons[0])}
	}
	token, err := proof.Sign(k.key, k.id, proof.Claims{Nonce: uuid.NewString(), Method: in.Method, URL: in.URL, Platform: in.Platform, Purpose: in.Purpose,
		IssuedAt: in.IssuedAt.Unix(), ExpiresAt: in.IssuedAt.Add(time.Duration(p.TTLSeconds) * time.Second).Unix(), ID: in.ID})
	if errors.Is(err, proof.ErrOversized) {
		return nil, "", 0, &edgerequest.Error{Kind: edgerequest.Security, Cause: err}
	}
	if err != nil {
		return nil, "", 0, &edgerequest.Error{Kind: edgerequest.Signature, Cause: err}
	}
	headers := in.Headers.Clone()
	headers.Set("X-HeyBlog-Proof", token)
	headers.Set("User-Agent", s.userAgent(in.Purpose, in.Platform, token))
	headers, err = edgerequest.SafeHeaders(headers)
	if err != nil {
		return nil, "", 0, err
	}
	if err = recordSigning(ctx, tx, s.repository.now(), in.Purpose, string(in.Platform), true); err != nil {
		return nil, "", 0, err
	}
	return headers, k.id, p.Revision, nil
}

func (s *Signing) Policy(ctx context.Context) (Policy, error) {
	p, err := readSigningState(ctx, s.repository.db, "")
	return p.Policy, err
}

func (s *Signing) SetPolicy(ctx context.Context, actor string, p Policy) error {
	if p.RotationDays < 1 || p.RotationDays > 365 || p.TTLSeconds < 60 || p.TTLSeconds > 300 {
		return invalid(errors.New("invalid signing policy"))
	}
	return s.repository.transaction(ctx, func(tx pgx.Tx) error {
		previous, err := readSigningState(ctx, tx, " FOR UPDATE")
		if err != nil {
			return err
		}
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.signing_policy SET enabled=$1,rotation_days=$2,ttl_seconds=$3,
 revision=revision+1 WHERE id=1 AND revision=$4`, p.Enabled, p.RotationDays, p.TTLSeconds, p.Revision)); err != nil {
			return err
		}
		p.Revision++
		return signingEvent(ctx, tx, actor, "", "policy_updated", &SigningDetails{Before: &previous.Policy, After: &p})
	})
}
