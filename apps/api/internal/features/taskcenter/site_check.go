package taskcenter

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
	"heyblog.local/edgerequest"
)

// SignSiteCheck uses the live signing policy and paired executor without a worker lease.
func (s *Signing) SignSiteCheck(ctx context.Context, attempt, platform, address string) (edgerequest.Endpoint, http.Header, error) {
	var endpoint edgerequest.Endpoint
	var headers http.Header
	canonical, err := probeAddress(address)
	if err != nil || canonical != address || (platform != "CF" && platform != "EO") {
		return endpoint, nil, edgeInvalid("invalid inspection target")
	}
	r := s.repository
	err = r.transaction(ctx, func(tx pgx.Tx) error {
		now := r.now()
		var blocked bool
		if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM operations.platform_backoff WHERE platform=$1 AND (retry_at>$2 OR probe_until>$2))`, platform, now).Scan(&blocked); e != nil {
			return e
		}
		if blocked {
			return signingUnavailable("platform_backoff")
		}
		var e error
		headers, _, _, e = s.sign(ctx, tx, signingRequest{Purpose: "probe", ID: attempt, Platform: edgerequest.Provider(platform), Method: "GET", URL: address, Headers: make(http.Header), IssuedAt: now})
		if e != nil {
			return e
		}
		endpoint.URL, endpoint.Token, e = r.edgePermit(ctx, tx, platform, "GET", address, headers.Get("X-HeyBlog-Proof"), now)
		return e
	})
	return endpoint, headers, err
}
