package taskcenter

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"heyblog-api/internal/domain/proof"
	"heyblog-api/internal/platform/apperror"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const edgeActivationDelay = 5 * time.Second

type EdgeKey struct {
	JWK         proof.JWK `json:"jwk"`
	Fingerprint string    `json:"fingerprint"`
}
type EdgeConnection struct {
	Refresh             *edgeRefresh `json:"jwks,omitempty"`
	Platform            string       `json:"platform"`
	Revision            int          `json:"revision"`
	URL                 string       `json:"url"`
	Enabled             bool         `json:"enabled"`
	Active              *EdgeKey     `json:"active"`
	Pending             *EdgeKey     `json:"pending"`
	Retired             *EdgeKey     `json:"retired"`
	RetiredAt           *time.Time   `json:"retired_at"`
	RetiredUntil        *time.Time   `json:"retired_until"`
	RevokedAt           *time.Time   `json:"revoked_at"`
	LastJWKSCheckedAt   *time.Time   `json:"last_jwks_checked_at"`
	LastJWKSCheckOK     bool         `json:"last_jwks_check_ok"`
	LastJWKSError       string       `json:"last_jwks_error"`
	VerifiedURL         string       `json:"verified_url"`
	VerifiedUntil       *time.Time   `json:"verified_until"`
	ActivationNotBefore *time.Time   `json:"activation_not_before"`
	LastCheckAt         *time.Time   `json:"last_check_at"`
	LastCheckOK         bool         `json:"last_check_ok"`
}
type EdgeEvent struct {
	Platform string    `json:"platform"`
	Action   string    `json:"action"`
	ActorID  string    `json:"actor_id"`
	At       time.Time `json:"at"`
	Success  bool      `json:"success"`
}
type edgeRow struct {
	platform, url                      string
	revision                           int
	enabled                            bool
	activeID, pendingID, verifiedID    *string
	activePrivate, pendingPrivate      []byte
	activePublic, pendingPublic        []byte
	retiredID                          *string
	retiredPublic                      []byte
	retiredAt, retiredUntil, revokedAt *time.Time
	refreshedAt, checkedAt             *time.Time
	etag, cache, refreshID, checkError string
	checkOK                            bool
	verifiedURL                        string
	verifiedUntil, lastCheckAt         *time.Time
	lastCheckOK                        bool
}

func edgeInvalid(message string) error {
	return apperror.New(apperror.KindValidation, "invalid_task", message)
}

const edgeColumns = `SELECT platform,url,revision,enabled,active_key_id::text,active_private_key,active_public_key,
 pending_key_id::text,pending_private_key,pending_public_key,verified_url,verified_key_id::text,verified_until,last_check_at,last_check_ok,
 retired_key_id::text,retired_public_key,retired_at,retired_until,revoked_at,
 last_jwks_refreshed_at,COALESCE(last_jwks_etag,''),COALESCE(last_jwks_cache,''),COALESCE(last_jwks_key_id::text,''),
 last_jwks_checked_at,last_jwks_check_ok,last_jwks_error FROM operations.edge_connections`

func scanEdge(row pgx.Row) (edgeRow, error) {
	var r edgeRow
	err := row.Scan(&r.platform, &r.url, &r.revision, &r.enabled, &r.activeID, &r.activePrivate, &r.activePublic,
		&r.pendingID, &r.pendingPrivate, &r.pendingPublic, &r.verifiedURL, &r.verifiedID, &r.verifiedUntil, &r.lastCheckAt, &r.lastCheckOK,
		&r.retiredID, &r.retiredPublic, &r.retiredAt, &r.retiredUntil, &r.revokedAt, &r.refreshedAt, &r.etag, &r.cache, &r.refreshID, &r.checkedAt, &r.checkOK, &r.checkError)
	return r, err
}
func edgeRowQuery(ctx context.Context, db taskDatabase, platform, lock string) (edgeRow, error) {
	return scanEdge(db.QueryRow(ctx, edgeColumns+" WHERE platform=$1"+lock, platform))
}
func edgeKey(id *string, raw []byte) *EdgeKey {
	if id == nil || len(raw) == 0 {
		return nil
	}
	var jwk proof.JWK
	if json.Unmarshal(raw, &jwk) != nil {
		return nil
	}
	return &EdgeKey{JWK: jwk, Fingerprint: jwk.KeyID}
}

// A verified active key can be re-enabled immediately. Only a new key needs
// time for in-flight JWKS reads and unknown-key refresh suppression to expire.
func (r edgeRow) activationWindow(now time.Time) (notBefore *time.Time, verified bool) {
	candidate := r.pendingID
	if candidate == nil {
		candidate = r.activeID
	}
	if candidate == nil || r.verifiedID == nil || *candidate != *r.verifiedID || r.verifiedURL == "" ||
		r.verifiedUntil == nil || !now.Before(*r.verifiedUntil) || !r.lastCheckOK || r.lastCheckAt == nil {
		return nil, false
	}
	if r.pendingID == nil {
		return nil, true
	}
	start := r.lastCheckAt.UTC().Add(edgeActivationDelay)
	return &start, true
}

func (r edgeRow) dto(now time.Time) EdgeConnection {
	c := EdgeConnection{Platform: r.platform, Revision: r.revision, URL: r.url, Enabled: r.enabled,
		Active: edgeKey(r.activeID, r.activePublic), Pending: edgeKey(r.pendingID, r.pendingPublic),
		VerifiedURL: r.verifiedURL, VerifiedUntil: r.verifiedUntil, LastCheckAt: r.lastCheckAt, LastCheckOK: r.lastCheckOK,
		RevokedAt: r.revokedAt, LastJWKSCheckedAt: r.checkedAt, LastJWKSCheckOK: r.checkOK, LastJWKSError: r.checkError}
	c.ActivationNotBefore, _ = r.activationWindow(now)
	if r.retiredUntil != nil && now.Before(*r.retiredUntil) {
		c.Retired, c.RetiredAt, c.RetiredUntil = edgeKey(r.retiredID, r.retiredPublic), r.retiredAt, r.retiredUntil
	}
	if r.refreshedAt != nil {
		c.Refresh = &edgeRefresh{KeyID: r.refreshID, RefreshedAt: *r.refreshedAt, ETag: r.etag, Cache: r.cache}
	}
	return c
}
func validEdgeURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Path == "/v1/execute"
}
func edgeURL(raw string) string { return strings.TrimRight(raw, "/") }
func edgePairURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.Path = "/v1"
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}
func (r *Repository) EdgeConnections(ctx context.Context) ([]EdgeConnection, error) {
	rows, err := r.db.Query(ctx, edgeColumns+" ORDER BY platform")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeConnection{}
	for rows.Next() {
		x, err := scanEdge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x.dto(r.now()))
	}
	return out, rows.Err()
}
func (r *Repository) EdgeEvents(ctx context.Context, platform string) ([]EdgeEvent, error) {
	rows, err := r.db.Query(ctx, `SELECT platform,COALESCE(actor_id::text,''),action,at,success FROM operations.edge_connection_events WHERE platform=$1 ORDER BY at DESC LIMIT 100`, platform)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeEvent{}
	for rows.Next() {
		var x EdgeEvent
		if err := rows.Scan(&x.Platform, &x.ActorID, &x.Action, &x.At, &x.Success); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (r *Repository) EdgeEventsAll(ctx context.Context) ([]EdgeEvent, error) {
	rows, err := r.db.Query(ctx, `SELECT platform,COALESCE(actor_id::text,''),action,at,success FROM operations.edge_connection_events ORDER BY at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeEvent{}
	for rows.Next() {
		var x EdgeEvent
		if err := rows.Scan(&x.Platform, &x.ActorID, &x.Action, &x.At, &x.Success); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (r *Repository) edgeEvent(ctx context.Context, tx pgx.Tx, platform, actor, action string, success bool) error {
	_, err := tx.Exec(ctx, `INSERT INTO operations.edge_connection_events(platform,actor_id,action,success) VALUES($1,NULLIF($2,'')::uuid,$3,$4)`, platform, actor, action, success)
	return err
}
func (r *Repository) edgeConnectionLatest(ctx context.Context, platform string) (EdgeConnection, error) {
	x, e := edgeRowQuery(ctx, r.db, platform, "")
	return x.dto(r.now()), e
}
func (r *Repository) EdgeGenerate(ctx context.Context, actor, platform string, revision int) (EdgeConnection, error) {
	if platform != "CF" && platform != "EO" {
		return EdgeConnection{}, edgeInvalid("invalid platform")
	}
	if len(r.master) != 32 {
		return EdgeConnection{}, apperror.New(apperror.KindConflict, "master_key_missing", "edge credentials are not ready")
	}
	key, err := proof.GenerateKey()
	if err != nil {
		return EdgeConnection{}, err
	}
	id := uuid.NewString()
	jwk, err := proof.PublicKey(&key.PublicKey, id)
	if err != nil {
		return EdgeConnection{}, err
	}
	private, err := proof.Encrypt(r.master, id, key)
	if err != nil {
		return EdgeConnection{}, err
	}
	pub, _ := json.Marshal(jwk)
	err = r.transaction(ctx, func(tx pgx.Tx) error {
		old, e := edgeRowQuery(ctx, tx, platform, " FOR UPDATE")
		if e != nil {
			return e
		}
		if old.revision != revision || old.pendingID != nil || (old.retiredUntil != nil && r.now().Before(*old.retiredUntil)) {
			return conflict()
		}
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET pending_key_id=$2,pending_private_key=$3,pending_public_key=$4,verified_url='',verified_key_id=NULL,verified_until=NULL,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$5`, platform, id, private, pub, revision)); err != nil {
			return err
		}
		return r.edgeEvent(ctx, tx, platform, actor, "generate", true)
	})
	if err != nil {
		return EdgeConnection{}, err
	}
	return r.edgeConnectionLatest(ctx, platform)
}
func (r *Repository) EdgeDiscard(ctx context.Context, actor, platform string, revision int) (EdgeConnection, error) {
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		old, e := edgeRowQuery(ctx, tx, platform, " FOR UPDATE")
		if e != nil {
			return e
		}
		if old.revision != revision {
			return conflict()
		}
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET pending_key_id=NULL,pending_private_key=NULL,pending_public_key=NULL,verified_url='',verified_key_id=NULL,verified_until=NULL,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$2`, platform, revision)); err != nil {
			return err
		}
		return r.edgeEvent(ctx, tx, platform, actor, "discard", true)
	})
	if err != nil {
		return EdgeConnection{}, err
	}
	return r.edgeConnectionLatest(ctx, platform)
}
func edgeBinding(method, rawURL, proofHeader string) string {
	sum := sha256.Sum256([]byte(method + "\n" + rawURL + "\n" + proofHeader))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type edgeClaims struct {
	Aud      string `json:"aud"`
	Platform string `json:"platform"`
	Purpose  string `json:"purpose"`
	IAT      int64  `json:"iat"`
	EXP      int64  `json:"exp"`
	JTI      string `json:"jti"`
	Binding  string `json:"binding"`
}

func edgeToken(key *ecdsa.PrivateKey, kid, aud, platform, purpose, binding, jti string, now time.Time) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "typ": "edge+jwt", "kid": kid})
	claims, _ := json.Marshal(edgeClaims{Aud: aud, Platform: platform, Purpose: purpose, IAT: now.Unix(), EXP: now.Add(60 * time.Second).Unix(), JTI: jti, Binding: binding})
	enc := base64.RawURLEncoding.EncodeToString
	input := enc(header) + "." + enc(claims)
	sum := sha256.Sum256([]byte(input))
	rr, ss, e := ecdsa.Sign(rand.Reader, key, sum[:])
	if e != nil {
		return "", e
	}
	sig := make([]byte, 64)
	rr.FillBytes(sig[:32])
	ss.FillBytes(sig[32:])
	return input + "." + enc(sig), nil
}
func (r *Repository) edgePermit(ctx context.Context, tx pgx.Tx, platform, method, rawURL, proofHeader string, now time.Time) (string, string, error) {
	x, e := edgeRowQuery(ctx, tx, platform, " FOR SHARE")
	if e != nil {
		return "", "", e
	}
	if r.local != nil && (r.local.Endpoints[platform] != x.url || !r.local.Allows(rawURL)) {
		return "", "", signingUnavailable("edge_unavailable")
	}
	if !x.enabled || x.url == "" || x.activeID == nil || len(x.activePrivate) == 0 {
		return "", "", signingUnavailable("edge_unavailable")
	}
	key, e := proof.Decrypt(r.master, *x.activeID, x.activePrivate)
	if e != nil {
		return "", "", apperror.New(apperror.KindConflict, "master_key_missing", "edge credentials are not ready")
	}
	token, e := edgeToken(key, *x.activeID, x.url, platform, "execute", edgeBinding(method, rawURL, proofHeader), uuid.NewString(), now)
	return x.url, token, e
}
func (r *Repository) EdgeActivate(ctx context.Context, actor, platform string, revision int) (EdgeConnection, error) {
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		x, e := edgeRowQuery(ctx, tx, platform, " FOR UPDATE")
		if e != nil {
			return e
		}
		if x.revision != revision {
			return conflict()
		}
		now := r.now()
		notBefore, verified := x.activationWindow(now)
		if !verified {
			return apperror.New(apperror.KindConflict, "edge_pair_failed", "verify the edge connection before activating")
		}
		if notBefore != nil && now.Before(*notBefore) {
			return apperror.New(apperror.KindConflict, "edge_activation_pending", "the new edge key is not ready for activation")
		}
		if x.pendingID != nil && x.retiredUntil != nil && now.Before(*x.retiredUntil) {
			return conflict()
		}
		// Never transfer an old audience's execution authority to another endpoint.
		rotation := x.pendingID != nil && x.activeID != nil && x.enabled && x.url == x.verifiedURL
		clearOld := x.url != x.verifiedURL || x.pendingID != nil
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET
 retired_key_id=CASE WHEN $3 THEN active_key_id WHEN NOT $4 THEN retired_key_id END,
 retired_public_key=CASE WHEN $3 THEN active_public_key WHEN NOT $4 THEN retired_public_key END,
 retired_at=CASE WHEN $3 THEN $5::timestamptz WHEN NOT $4 THEN retired_at END,
 retired_until=CASE WHEN $3 THEN $5::timestamptz+interval '65 seconds' WHEN NOT $4 THEN retired_until END,
 active_key_id=COALESCE(pending_key_id,active_key_id),active_private_key=COALESCE(pending_private_key,active_private_key),
 active_public_key=COALESCE(pending_public_key,active_public_key),pending_key_id=NULL,pending_private_key=NULL,pending_public_key=NULL,
 url=verified_url,enabled=true,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$2`,
			platform, revision, rotation, clearOld, now)); err != nil {
			return err
		}
		return r.edgeEvent(ctx, tx, platform, actor, "activate", true)
	})
	if err != nil {
		return EdgeConnection{}, err
	}
	return r.edgeConnectionLatest(ctx, platform)
}
func (r *Repository) EdgeDisable(ctx context.Context, actor, platform string, revision int) (EdgeConnection, error) {
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		if _, e := edgeRowQuery(ctx, tx, platform, " FOR UPDATE"); e != nil {
			return e
		}
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET enabled=false,retired_key_id=NULL,retired_public_key=NULL,retired_at=NULL,retired_until=NULL,verified_url='',verified_until=NULL,verified_key_id=NULL,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$2`, platform, revision)); err != nil {
			return err
		}
		return r.edgeEvent(ctx, tx, platform, actor, "disable", true)
	})
	if err != nil {
		return EdgeConnection{}, err
	}
	return r.edgeConnectionLatest(ctx, platform)
}

func (r *Repository) EdgeRevoke(ctx context.Context, actor, platform string, revision int) (EdgeConnection, error) {
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET enabled=false,url='',
 active_key_id=NULL,active_private_key=NULL,active_public_key=NULL,
 pending_key_id=NULL,pending_private_key=NULL,pending_public_key=NULL,
 retired_key_id=NULL,retired_public_key=NULL,retired_at=NULL,retired_until=NULL,
 verified_key_id=NULL,verified_url='',verified_until=NULL,last_check_at=NULL,last_check_ok=false,
 last_jwks_refreshed_at=NULL,last_jwks_etag=NULL,last_jwks_cache=NULL,last_jwks_key_id=NULL,
 last_jwks_checked_at=NULL,last_jwks_check_ok=false,last_jwks_error='',
 revoked_at=$3,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$2`, platform, revision, r.now())); err != nil {
			return err
		}
		return r.edgeEvent(ctx, tx, platform, actor, "revoke", true)
	})
	if err != nil {
		return EdgeConnection{}, err
	}
	return r.edgeConnectionLatest(ctx, platform)
}
