package taskcenter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"heyblog-api/internal/domain/proof"
	"heyblog-api/internal/platform/apperror"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

func (r *Repository) EdgeVerify(ctx context.Context, cache *redis.Client, actor, platform string, revision int, rawURL string) (EdgeConnection, error) {
	return r.verifyConnection(ctx, cache, actor, platform, revision, rawURL, nil)
}

func pairingUnavailable() error {
	return apperror.New(apperror.KindUnavailable, "edge_unavailable", "edge pairing is unavailable")
}

// Network calls may re-enter the API. Take no lock or pool lease across them.
func (r *Repository) verifyConnection(ctx context.Context, cache *redis.Client, actor, platform string, revision int, rawURL string, receipt *mutation[EdgeConnection]) (EdgeConnection, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if receipt != nil {
		var prior EdgeConnection
		err := r.db.QueryRow(ctx, `SELECT result FROM operations.task_idempotency WHERE scope=$1 AND key=$2`, receipt.Scope, receipt.Key).Scan(&prior)
		if !noRows(err) {
			return prior, err
		}
	}
	x, err := edgeRowQuery(ctx, r.db, platform, "")
	if err != nil {
		return EdgeConnection{}, err
	}
	if x.revision != revision {
		return EdgeConnection{}, conflict()
	}
	if receipt != nil {
		rawURL = x.url
	}
	if !validEdgeURL(rawURL) || r.local != nil && rawURL != r.local.Endpoints[platform] {
		return EdgeConnection{}, edgeInvalid("endpoint must be an HTTPS /v1/execute URL")
	}
	kid, priv := x.pendingID, x.pendingPrivate
	if kid == nil {
		kid, priv = x.activeID, x.activePrivate
	}
	if kid == nil || len(priv) == 0 {
		return EdgeConnection{}, apperror.New(apperror.KindConflict, "edge_pair_failed", "generate a key before pairing")
	}
	// Reserve the end of the budget for a bounded status write, even on timeout.
	deadline, _ := ctx.Deadline()
	network, stop := context.WithDeadline(ctx, deadline.Add(-100*time.Millisecond))
	var refresh edgeRefresh
	failure := r.pair(network, cache, platform, rawURL, *kid, priv, &refresh)
	category := ""
	if failure != nil {
		category = "unavailable"
		if errors.Is(network.Err(), context.DeadlineExceeded) {
			category = "timeout"
			failure = pairingUnavailable()
		} else if app, ok := errors.AsType[*apperror.Error](failure); ok && app.Kind() == apperror.KindConflict {
			category = "rejected"
		}
	}
	stop()
	save := func(repo *Repository) (EdgeConnection, error) {
		var updated EdgeConnection
		err := repo.transaction(ctx, func(tx pgx.Tx) error {
			// The conditional update rechecks both the revision and selected key under lock.
			const match = ` WHERE platform=$1 AND revision=$2 AND COALESCE(pending_key_id,active_key_id)=$3`
			now := r.now()
			if failure != nil {
				if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET
 last_check_at=$4,last_check_ok=false,last_jwks_checked_at=$4,last_jwks_check_ok=false,last_jwks_error=$5,
 verified_until=NULL,verified_key_id=NULL,verified_url='',updated_at=now()`+match, platform, revision, *kid, now, category)); err != nil {
					return err
				}
			} else if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.edge_connections SET
 url=CASE WHEN active_key_id IS NULL OR NOT enabled THEN $5 ELSE url END,
 verified_url=$5,verified_key_id=$3,verified_until=$4::timestamptz+interval '5 minutes',
 last_check_at=$4,last_check_ok=true,last_jwks_checked_at=$4,last_jwks_check_ok=true,last_jwks_error='',
 last_jwks_key_id=$3,last_jwks_refreshed_at=$6,last_jwks_etag=$7,last_jwks_cache=$8,
 revision=revision+1,updated_at=now()`+match, platform, revision, *kid, now, rawURL, refresh.RefreshedAt, refresh.ETag, refresh.Cache)); err != nil {
				return err
			}
			if err := repo.edgeEvent(ctx, tx, platform, actor, "verify", failure == nil); err != nil {
				return err
			}
			var err error
			updated, err = repo.scoped(tx).edgeConnectionLatest(ctx, platform)
			return err
		})
		return updated, err
	}
	if failure == nil && receipt != nil {
		return mutate(ctx, r, *receipt, save)
	}
	updated, err := save(r)
	if err != nil {
		return EdgeConnection{}, err
	}
	if failure != nil {
		return EdgeConnection{}, failure
	}
	return updated, nil
}

func (r *Repository) pair(ctx context.Context, cache *redis.Client, platform, rawURL, kid string, priv []byte, refresh *edgeRefresh) error {
	if cache == nil {
		return pairingUnavailable()
	}
	var result struct {
		Platform  string      `json:"platform"`
		Challenge string      `json:"challenge"`
		Kid       string      `json:"kid"`
		JWKS      edgeRefresh `json:"jwks"`
	}
	keys, e := r.keySet(ctx, edgePath)
	if e != nil {
		return e
	}
	expected, e := keys.response("")
	if e != nil {
		return e
	}
	key, e := proof.Decrypt(r.master, kid, priv)
	if e != nil {
		return apperror.New(apperror.KindConflict, "master_key_missing", "edge credentials are not ready")
	}
	challengeURL := edgePairURL(rawURL) + "/pair/challenge"
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, challengeURL, nil)
	resp, e := r.keyClient().Do(req)
	if e != nil {
		return pairingUnavailable()
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 500 || resp.StatusCode == 429 {
		return pairingUnavailable()
	}
	if resp.StatusCode != http.StatusOK {
		return apperror.New(apperror.KindConflict, "edge_pair_failed", "edge pairing was rejected")
	}
	var ch struct {
		Challenge string `json:"challenge"`
		Platform  string `json:"platform"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&ch) != nil || ch.Platform != platform || len(ch.Challenge) != 43 {
		return apperror.New(apperror.KindConflict, "edge_pair_failed", "edge pairing was rejected")
	}
	jti := uuid.NewString()
	tok, e := edgeToken(key, kid, edgeURL(rawURL), platform, "pair", ch.Challenge, jti, r.now())
	if e != nil {
		return e
	}
	verify, _ := http.NewRequestWithContext(ctx, http.MethodPost, edgePairURL(rawURL)+"/pair/verify", nil)
	verify.Header.Set("Authorization", "Bearer "+tok)
	vr, e := r.keyClient().Do(verify)
	if e != nil {
		return pairingUnavailable()
	}
	defer func() { _ = vr.Body.Close() }()
	if vr.StatusCode >= 500 || vr.StatusCode == 429 {
		return pairingUnavailable()
	}
	if vr.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(vr.Body, 2048)).Decode(&result) != nil ||
		result.Platform != platform || result.Kid != kid || result.Challenge != ch.Challenge ||
		result.JWKS.ETag != expected.ETag || (result.JWKS.Cache != "refreshed" && result.JWKS.Cache != "revalidated") ||
		result.JWKS.RefreshedAt.Before(time.Now().Add(-time.Minute)) || result.JWKS.RefreshedAt.After(time.Now().Add(time.Minute)) {
		return apperror.New(apperror.KindConflict, "edge_pair_failed", "edge pairing was rejected")
	}
	// Confirm the shared API consumed this exact pairing token. An echoed
	// challenge and cache metadata alone do not prove a successful pairing.
	receipt, e := cache.Get(ctx, replayPrefix+"jti:"+jti).Result()
	if e != nil && !errors.Is(e, redis.Nil) {
		return pairingUnavailable()
	}
	if e != nil || receipt != ch.Challenge {
		return apperror.New(apperror.KindConflict, "edge_pair_failed", "edge pairing was rejected")
	}

	*refresh = result.JWKS
	return nil
}
