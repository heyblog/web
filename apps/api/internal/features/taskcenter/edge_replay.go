package taskcenter

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"heyblog-api/internal/platform/apperror"
	"heyblog-api/internal/platform/httpapi"
	"heyblog-api/internal/platform/ratelimit"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"heyblog.local/edgerequest/proof"
)

const replayPrefix = "heyblog:edge:v1:"

var consumeOnce = redis.NewScript(`
if ARGV[1] ~= '' and redis.call('GET',KEYS[2]) ~= ARGV[1] then return 0 end
if not redis.call('SET',KEYS[1],ARGV[2],'EX',65,'NX') then return 0 end
if ARGV[1] ~= '' then redis.call('DEL',KEYS[2]) end
if redis.call('EXISTS',KEYS[3])==1 then
 local chain=cjson.decode(redis.call('GET',KEYS[3]))
 if chain.Attempt and chain.Attempt~='' then
  redis.call('SET',ARGV[3]..chain.Attempt,'1','EX',300)
  if chain.Kind=='site' and chain.RootAttempt and chain.HostDigest then
    redis.call('SET',ARGV[3]..chain.RootAttempt,chain.HostDigest,'EX',300)
  end
 end
 redis.call('RENAME',KEYS[3],KEYS[4])
 redis.call('EXPIRE',KEYS[4],65)
 return 2
end
return 1`)

func edgeDenied() error {
	return apperror.New(apperror.KindUnauthorized, apperror.CodeUnauthorized, "edge authorization failed")
}

func (r *Repository) consumeEdge(ctx context.Context, cache *redis.Client, token string, sample *consumeSample, continuation *string) error {
	var claims edgeClaims
	var header proof.Header
	parts := strings.Split(token, ".")
	if strings.ContainsAny(token, "\r\n") || len(parts) != 3 || len(token) > 8192 {
		return edgeDenied()
	}
	decode := base64.RawURLEncoding.Strict().DecodeString
	h, e1 := decode(parts[0])
	p, e2 := decode(parts[1])
	sig, e3 := decode(parts[2])
	if e1 != nil || e2 != nil || e3 != nil || len(sig) != 64 || json.Unmarshal(h, &header, json.RejectUnknownMembers(true)) != nil || json.Unmarshal(p, &claims, json.RejectUnknownMembers(true)) != nil ||
		header.Type != "edge+jwt" || header.Algorithm != "ES256" || uuid.Validate(header.KeyID) != nil || uuid.Validate(claims.JTI) != nil ||
		(claims.Platform != "CF" && claims.Platform != "EO") || !validEdgeURL(claims.Aud) ||
		(claims.Purpose != "execute" && claims.Purpose != "pair") {
		return edgeDenied()
	}
	now := r.now().Unix()
	binding, err := decode(claims.Binding)
	if err != nil || len(binding) != 32 || claims.IAT > now+5 || claims.EXP <= now || claims.EXP <= claims.IAT || claims.IAT < claims.EXP-60 {
		return edgeDenied()
	}
	// Serialize revocation with the atomic consume. A writer must either win before
	// this read, or wait until Redis has accepted/rejected this token.
	pool, ok := r.db.(*pgxpool.Pool)
	if !ok || pool == nil {
		return consumeUnavailable("postgres")
	}
	started := time.Now()
	conn, err := pool.Acquire(ctx)
	sample.wait = time.Since(started)
	if err != nil {
		return consumeUnavailable("postgres")
	}
	defer conn.Release()
	started = time.Now()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return consumeUnavailable("postgres")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var jwk proof.JWK
	var until *time.Time
	err = tx.QueryRow(ctx, `SELECT CASE WHEN active_key_id=$2 THEN active_public_key
 WHEN pending_key_id=$2 THEN pending_public_key ELSE retired_public_key END,
 CASE WHEN retired_key_id=$2 THEN retired_until END
 FROM operations.edge_connections WHERE platform=$1 AND
 (($3='execute' AND enabled AND url=$4 AND (active_key_id=$2 OR
 (retired_key_id=$2 AND retired_until>$5 AND retired_at >= $6)))
 OR ($3='pair' AND (pending_key_id=$2 OR active_key_id=$2))) FOR SHARE`,
		claims.Platform, header.KeyID, claims.Purpose, claims.Aud, r.now(), time.Unix(claims.IAT, 0)).Scan(&jwk, &until)
	sample.query = time.Since(started)
	if errors.Is(err, pgx.ErrNoRows) {
		return edgeDenied()
	}
	if err != nil {
		return consumeUnavailable("postgres")
	}
	public, err := r.edgeKeys.parse(jwk)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || jwk.KeyID != header.KeyID || !ecdsa.Verify(public, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return edgeDenied()
	}
	expected := ""
	if claims.Purpose == "pair" {
		expected = claims.Platform + "\n" + claims.Aud
	}
	started = time.Now()
	key := uuid.NewString()
	used, err := consumeOnce.Run(ctx, cache, []string{replayPrefix + "jti:" + claims.JTI, replayPrefix + "nonce:" + claims.Binding, chainKey(token), activeChain + key}, expected, claims.Binding, replayPrefix+"received:").Int()
	sample.redis = time.Since(started)
	if err != nil {
		return consumeUnavailable("redis")
	}
	if used == 2 {
		*continuation = key
	} else if used != 1 {
		sample.replay = true
		return edgeDenied()
	}
	if err := tx.Commit(ctx); err != nil {
		return consumeUnavailable("postgres")
	}
	checked := r.now()
	if claims.EXP <= checked.Unix() || until != nil && !checked.Before(*until) {
		return edgeDenied()
	}
	return nil
}

type edgeChallenge struct {
	Platform string `json:"platform" enum:"CF,EO"`
	Aud      string `json:"aud" maxLength:"4096"`
}
type challengeResult struct {
	Challenge string `json:"challenge"`
}
type consumeInput struct {
	Body struct {
		Token string `json:"token" maxLength:"8192"`
	}
}
type consumed struct {
	Continuation string `header:"X-HeyBlog-Continuation"`
	CacheControl string `header:"Cache-Control"`
}

func (r Routes) limit(ctx context.Context, name, id string, n int64) error {
	if r.Redis == nil {
		return apperror.New(apperror.KindUnavailable, apperror.CodeServiceUnavailable, "verification is unavailable")
	}
	decision, err := ratelimit.New(r.Redis).Allow(ctx, id, ratelimit.Policy{Name: name, Capacity: n, RefillTokens: n, RefillInterval: time.Minute})
	return httpapi.EnforceRateLimitDecisionForRequest(ctx, decision, err)
}

func consumeUnavailable(component string) error {
	return apperror.New(apperror.KindUnavailable, apperror.CodeServiceUnavailable, "verification is unavailable").WithDiagnostics([]apperror.Diagnostic{{Key: "component", Value: component}})
}

func registerReplay(api huma.API, r Routes) {
	metrics := new(consumeMetrics)
	httpapi.RegisterInternal(api, huma.Operation{OperationID: "edge-challenge", Method: http.MethodPost, Path: "/api/edge/challenge", MaxBodyBytes: 8192, Errors: []int{422, 429, 503}}, func(ctx context.Context, in *bodyInput[edgeChallenge]) (*output[challengeResult], error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := r.limit(ctx, "edge-challenge-ip", httpapi.NativeContext(ctx).ClientIP(), 60); err != nil {
			return nil, err
		}
		if !validEdgeURL(in.Body.Aud) {
			return nil, edgeInvalid("invalid audience")
		}
		if err := r.limit(ctx, "edge-challenge-site", in.Body.Aud, 60); err != nil {
			return nil, err
		}
		var nonce [32]byte
		rand.Read(nonce[:])
		challenge := base64.RawURLEncoding.EncodeToString(nonce[:])
		err := r.Redis.Set(ctx, replayPrefix+"nonce:"+challenge, in.Body.Platform+"\n"+in.Body.Aud, time.Minute).Err()
		if err != nil {
			return nil, consumeUnavailable("redis")
		}
		return response(challengeResult{challenge}, nil)
	})
	httpapi.RegisterInternal(api, huma.Operation{OperationID: "edge-consume", Method: http.MethodPost, Path: "/api/edge/consume", DefaultStatus: 204, MaxBodyBytes: 10000, Errors: []int{401, 422, 429, 503}}, func(ctx context.Context, in *consumeInput) (out *consumed, err error) {
		started := time.Now()
		var sample consumeSample
		defer func() { sample.elapsed = time.Since(started); metrics.record(r.Logger, sample, err) }()
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := r.limit(ctx, "edge-consume-ip", httpapi.NativeContext(ctx).ClientIP(), 12000); err != nil {
			return nil, err
		}
		var key string
		if err := r.Repository.consumeEdge(ctx, r.Redis, in.Body.Token, &sample, &key); err != nil {
			return nil, err
		}
		return &consumed{CacheControl: "no-store", Continuation: key}, nil
	})
}

// Cache only validated public coordinates, never database authorization state.
type edgeKeyCache struct {
	mu   sync.Mutex
	keys map[proof.JWK]*ecdsa.PublicKey
}

func (c *edgeKeyCache) parse(jwk proof.JWK) (*ecdsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if key := c.keys[jwk]; key != nil {
		return key, nil
	}
	key, err := proof.ParsePublicKey(jwk)
	if err != nil {
		return nil, err
	}
	if c.keys == nil || len(c.keys) >= 12 {
		c.keys = make(map[proof.JWK]*ecdsa.PublicKey)
	}
	c.keys[jwk] = key
	return key, nil
}
