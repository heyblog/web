package taskcenter

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"heyblog-api/internal/platform/apperror"
	"heyblog-api/internal/platform/httpapi"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"heyblog.local/edgerequest"
)

// SignSiteCheck uses the live signing policy and paired executor without a worker lease.
func (s *Signing) SignSiteCheck(ctx context.Context, cache *redis.Client, id, version, attempt, platform, address, upgradeKey, scope string, initial bool, custom http.Header) (edgerequest.Endpoint, http.Header, error) {
	var endpoint edgerequest.Endpoint
	var headers http.Header
	if custom == nil {
		custom = make(http.Header)
	}
	canonical, err := probeAddress(address)
	if err != nil || canonical != address || (platform != "CF" && platform != "EO") {
		return endpoint, nil, edgeInvalid("invalid inspection target")
	}
	r := s.repository
	err = r.transaction(ctx, func(tx pgx.Tx) error {
		var eligible bool
		if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM site_registry.sites s
 WHERE id=$1 AND revision::text=$2 AND visibility<>'REMOVED'
 AND NOT directory.is_redirected(s.id)
 AND NOT EXISTS(SELECT FROM site_review.site_audits WHERE site_id=s.id AND status='PENDING' AND action='DELETE'))`, id, version).Scan(&eligible); e != nil {
			return e
		}
		if !eligible {
			return conflict()
		}
		now := r.now()
		until, err := hostDeadline(ctx, tx, address, now)
		if err != nil {
			return err
		}
		kind := "target"
		var blocked *time.Time
		if e := tx.QueryRow(ctx, `SELECT greatest(retry_at,probe_until) FROM operations.platform_backoff WHERE platform=$1`, platform).Scan(&blocked); e != nil {
			return e
		}
		if blocked != nil && blocked.After(now) && (until == nil || blocked.After(*until)) {
			until = blocked
			kind = "platform"
		}
		if cache != nil && scope != "" {
			for _, k := range []string{"host:" + hostDigest(address), "platform:" + platform} {
				at, e := cache.Get(ctx, scope+k).Int64()
				if e != nil && !errors.Is(e, redis.Nil) {
					return e
				}
				if t := time.UnixMilli(at); t.After(now) && (until == nil || t.After(*until)) {
					until = &t
					kind = "target"
					if k == "platform:"+platform {
						kind = "platform"
					}
				}
			}
		}
		if until != nil {
			if native := httpapi.NativeContext(ctx); native != nil {
				native.Header("X-HeyBlog-Cooldown", kind)
				native.Header("Retry-After", strconv.FormatInt(int64(until.Sub(now)/time.Second)+1, 10))
			}
			return apperror.New(apperror.KindRateLimited, apperror.CodeRateLimited, "inspection cooldown is active")
		}
		var e error
		headers, _, _, e = s.sign(ctx, tx, signingRequest{Purpose: "probe", ID: attempt, Platform: edgerequest.Provider(platform), Method: "GET", URL: address, Headers: custom, IssuedAt: now})
		if e != nil {
			return e
		}
		endpoint.URL, endpoint.Token, e = r.edgePermit(ctx, tx, platform, "GET", address, headers.Get("X-HeyBlog-Proof"), now)
		return e
	})
	if err == nil && cache != nil && initial {
		if upgradeKey != "" {
			if err = cache.Set(ctx, upgradeKey, addressDigest(address), 2*time.Minute).Err(); err != nil {
				return endpoint, nil, err
			}
		}
		err = rememberChain(ctx, cache, endpoint.Token, edgeChain{ClientScope: scope, Headers: custom, UpgradeKey: upgradeKey, Kind: "site", ID: id, Version: version, Attempt: attempt, Platform: platform, Method: "GET", Address: address})
	}
	return endpoint, headers, err
}
