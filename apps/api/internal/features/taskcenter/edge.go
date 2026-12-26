package taskcenter

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"heyblog-api/internal/domain/proof"
	"heyblog-api/internal/platform/apperror"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type EdgeKey struct {
	JWK         proof.JWK `json:"jwk"`
	Fingerprint string    `json:"fingerprint"`
}
type EdgeConnection struct {
	Platform      string     `json:"platform"`
	Revision      int        `json:"revision"`
	URL           string     `json:"url"`
	Enabled       bool       `json:"enabled"`
	Active        *EdgeKey   `json:"active"`
	Pending       *EdgeKey   `json:"pending"`
	VerifiedURL   string     `json:"verified_url"`
	VerifiedUntil *time.Time `json:"verified_until"`
	LastCheckAt   *time.Time `json:"last_check_at"`
	LastCheckOK   bool       `json:"last_check_ok"`
}
type EdgeEvent struct {
	Platform string    `json:"platform"`
	Action   string    `json:"action"`
	ActorID  string    `json:"actor_id"`
	At       time.Time `json:"at"`
	Success  bool      `json:"success"`
}
type edgeRow struct {
	platform, url                   string
	revision                        int
	enabled                         bool
	activeID, pendingID, verifiedID *string
	activePrivate, pendingPrivate   []byte
	activePublic, pendingPublic     []byte
	verifiedURL                     string
	verifiedUntil, lastCheckAt      *time.Time
	lastCheckOK                     bool
}
type edgeKeyRequest struct {
	Revision int `json:"revision"`
}

func edgeInvalid(message string) error {
	return apperror.New(apperror.KindValidation, "invalid_task", message)
}
func edgeRowQuery(ctx context.Context, db taskDatabase, platform, lock string) (edgeRow, error) {
	var r edgeRow
	err := db.QueryRow(ctx, `SELECT platform,url,revision,enabled,active_key_id::text,active_private_key,active_public_key,pending_key_id::text,pending_private_key,pending_public_key,verified_url,verified_key_id::text,verified_until,last_check_at,last_check_ok FROM operations.edge_connections WHERE platform=$1`+lock, platform).Scan(&r.platform, &r.url, &r.revision, &r.enabled, &r.activeID, &r.activePrivate, &r.activePublic, &r.pendingID, &r.pendingPrivate, &r.pendingPublic, &r.verifiedURL, &r.verifiedID, &r.verifiedUntil, &r.lastCheckAt, &r.lastCheckOK)
	return r, err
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
func edgeDTO(r edgeRow) EdgeConnection {
	return EdgeConnection{Platform: r.platform, Revision: r.revision, URL: r.url, Enabled: r.enabled, Active: edgeKey(r.activeID, r.activePublic), Pending: edgeKey(r.pendingID, r.pendingPublic), VerifiedURL: r.verifiedURL, VerifiedUntil: r.verifiedUntil, LastCheckAt: r.lastCheckAt, LastCheckOK: r.lastCheckOK}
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
	rows, err := r.db.Query(ctx, `SELECT platform,url,revision,enabled,active_key_id::text,active_private_key,active_public_key,pending_key_id::text,pending_private_key,pending_public_key,verified_url,verified_key_id::text,verified_until,last_check_at,last_check_ok FROM operations.edge_connections ORDER BY platform`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeConnection{}
	for rows.Next() {
		var x edgeRow
		if err := rows.Scan(&x.platform, &x.url, &x.revision, &x.enabled, &x.activeID, &x.activePrivate, &x.activePublic, &x.pendingID, &x.pendingPrivate, &x.pendingPublic, &x.verifiedURL, &x.verifiedID, &x.verifiedUntil, &x.lastCheckAt, &x.lastCheckOK); err != nil {
			return nil, err
		}
		out = append(out, edgeDTO(x))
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
	return edgeDTO(x), e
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
		if old.revision != revision {
			return conflict()
		}
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET pending_key_id=$2,pending_private_key=$3,pending_public_key=$4,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$5`, platform, id, private, pub, revision)); err != nil {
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
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET pending_key_id=NULL,pending_private_key=NULL,pending_public_key=NULL,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$2`, platform, revision)); err != nil {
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

func edgeToken(key *ecdsa.PrivateKey, kid, aud, platform, purpose, binding string, now time.Time) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "typ": "edge+jwt", "kid": kid})
	claims, _ := json.Marshal(edgeClaims{Aud: aud, Platform: platform, Purpose: purpose, IAT: now.Unix(), EXP: now.Add(60 * time.Second).Unix(), JTI: uuid.NewString(), Binding: binding})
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
	if !x.enabled || x.url == "" || x.activeID == nil || len(x.activePrivate) == 0 {
		return "", "", nil
	}
	key, e := proof.Decrypt(r.master, *x.activeID, x.activePrivate)
	if e != nil {
		return "", "", apperror.New(apperror.KindConflict, "master_key_missing", "edge credentials are not ready")
	}
	token, e := edgeToken(key, *x.activeID, x.url, platform, "execute", edgeBinding(method, rawURL, proofHeader), now)
	return x.url, token, e
}
func (r *Repository) EdgeVerify(ctx context.Context, actor, platform string, revision int, rawURL string) (EdgeConnection, error) {
	if !validEdgeURL(rawURL) {
		return EdgeConnection{}, edgeInvalid("endpoint must be an HTTPS /v1/execute URL")
	}
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		x, e := edgeRowQuery(ctx, tx, platform, " FOR UPDATE")
		if e != nil {
			return e
		}
		if x.revision != revision {
			return conflict()
		}
		kid, priv := x.pendingID, x.pendingPrivate
		if kid == nil {
			kid, priv = x.activeID, x.activePrivate
		}
		if kid == nil || len(priv) == 0 {
			return apperror.New(apperror.KindConflict, "edge_pair_failed", "generate a key before pairing")
		}
		key, e := proof.Decrypt(r.master, *kid, priv)
		if e != nil {
			return apperror.New(apperror.KindConflict, "master_key_missing", "edge credentials are not ready")
		}
		challengeURL := edgePairURL(rawURL) + "/pair/challenge"
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, challengeURL, nil)
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			return apperror.New(apperror.KindUnavailable, "edge_unavailable", "edge pairing is unavailable")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return apperror.New(apperror.KindConflict, "edge_pair_failed", "edge pairing was rejected")
		}
		var ch struct {
			Challenge string `json:"challenge"`
			Platform  string `json:"platform"`
		}
		if json.NewDecoder(resp.Body).Decode(&ch) != nil || ch.Platform != platform || len(ch.Challenge) < 32 {
			return apperror.New(apperror.KindConflict, "edge_pair_failed", "edge pairing was rejected")
		}
		tok, e := edgeToken(key, *kid, edgeURL(rawURL), platform, "pair", ch.Challenge, time.Now())
		if e != nil {
			return e
		}
		verify, _ := http.NewRequestWithContext(ctx, http.MethodPost, edgePairURL(rawURL)+"/pair/verify", nil)
		verify.Header.Set("Authorization", "Bearer "+tok)
		vr, e := http.DefaultClient.Do(verify)
		if e != nil {
			return apperror.New(apperror.KindUnavailable, "edge_unavailable", "edge pairing is unavailable")
		}
		defer vr.Body.Close()
		if vr.StatusCode != http.StatusOK {
			return apperror.New(apperror.KindConflict, "edge_pair_failed", "edge pairing was rejected")
		}
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET url=$2,verified_url=$2,verified_key_id=$3,verified_until=now()+interval '5 minutes',last_check_at=now(),last_check_ok=true,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$4`, platform, edgeURL(rawURL), *kid, revision)); err != nil {
			return err
		}
		return r.edgeEvent(ctx, tx, platform, actor, "verify", true)
	})
	if err != nil {
		return EdgeConnection{}, err
	}
	return r.edgeConnectionLatest(ctx, platform)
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
		if x.verifiedURL == "" || x.verifiedUntil == nil || !time.Now().Before(*x.verifiedUntil) {
			return apperror.New(apperror.KindConflict, "edge_pair_failed", "verify the edge connection before activating")
		}
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET active_key_id=pending_key_id,active_private_key=pending_private_key,active_public_key=pending_public_key,pending_key_id=NULL,pending_private_key=NULL,pending_public_key=NULL,url=verified_url,enabled=true,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$2`, platform, revision)); err != nil {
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
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET enabled=false,revision=revision+1,updated_at=now() WHERE platform=$1 AND revision=$2`, platform, revision)); err != nil {
			return err
		}
		return r.edgeEvent(ctx, tx, platform, actor, "disable", true)
	})
	if err != nil {
		return EdgeConnection{}, err
	}
	return r.edgeConnectionLatest(ctx, platform)
}
