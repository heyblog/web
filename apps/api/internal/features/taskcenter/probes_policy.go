package taskcenter

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"heyblog-api/internal/platform/apperror"

	"heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func probeAddress(raw string) (string, error) {
	address, err := edgerequest.NormalizeURL(raw)
	bad := invalid(errors.New("enter a public HTTP or HTTPS address"))
	if err != nil || len(address) > 4096 {
		return "", bad
	}
	target, err := url.Parse(address)
	if err != nil {
		return "", bad
	}
	host := strings.TrimSuffix(target.Hostname(), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		if !edgerequest.PublicIP(ip) {
			return "", bad
		}
	} else if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return "", bad
	}
	// Edge resolves each name and rejects non-public answers before dispatch.
	return address, nil
}

func probeBlog(ctx context.Context, tx pgx.Tx, shortID string) (string, error) {
	var raw string
	err := tx.QueryRow(ctx, `SELECT scheme||'://'||normalized_host||base_path FROM site_registry.sites
        WHERE short_id=$1 AND blog_status='BLOG' AND NOT directory.is_redirected(id) AND visibility IN ('VISIBLE','HIDDEN') FOR SHARE`, shortID).Scan(&raw)
	if err != nil {
		return "", err
	}
	return probeAddress(raw)
}

func probeConfig(ctx context.Context, tx pgx.Tx, id string) (RequestConfigInput, error) {
	var c RequestConfigInput
	err := tx.QueryRow(ctx, `SELECT name,purpose,revision,parameters FROM operations.request_configs
        WHERE id=$1 AND enabled AND NOT archived FOR SHARE`, id).Scan(&c.Name, &c.Purpose, &c.Revision, &c.Parameters)
	if err != nil {
		return c, err
	}
	_, err = requestParameters(c)
	return c, err
}

func (p *Probes) prepare(ctx context.Context, owner Actor, id string, input probeInput) ([]probeRoute, error) {
	if (input.ShortID == "") == (input.URL == "") {
		return nil, invalid(errors.New("choose a blog or enter an address"))
	}
	if input.URL != "" && !owner.System {
		return nil, apperror.New(apperror.KindForbidden, apperror.CodeForbidden, "only system administrators can enter a custom address")
	}
	var address string
	var cfg RequestConfigInput
	err := p.repo.transaction(ctx, func(tx pgx.Tx) error {
		var err error
		if input.ShortID != "" {
			address, err = probeBlog(ctx, tx, input.ShortID)
			if noRows(err) {
				return invalid(errors.New("choose a visible or hidden blog"))
			}
		} else {
			address, err = probeAddress(input.URL)
		}
		if err != nil {
			return err
		}
		cfg, err = probeConfig(ctx, tx, input.RequestConfigID)
		if noRows(err) {
			return invalid(errors.New("choose an enabled request configuration"))
		}
		if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	ready, err := p.repo.readiness(ctx)
	if err != nil {
		return nil, err
	}
	if len(ready.Platforms) != 2 {
		return nil, conflict()
	}
	now := p.repo.now()
	routes := make([]probeRoute, 0, len(ready.Platforms))
	for _, provider := range ready.Platforms {
		if input.Platform != "both" && input.Platform != provider.Platform {
			continue
		}
		work := taskprotocol.ProbeWork{ID: id, Platform: provider.Platform, Method: input.Method, URL: address, Deadline: now.Add(probeLifetime),
			TimeoutSeconds: cfg.Parameters.TimeoutSeconds, TransportAllowanceSeconds: cfg.Parameters.TransportAllowanceSeconds, MaxRedirects: cfg.Parameters.MaxRedirects, SameOrigin: !owner.System}
		path := taskprotocol.PathResult{Platform: provider.Platform}
		switch {
		case !p.repo.local.Allows(address):
			path.ErrorKind = "mock_target"
		case slices.Contains(provider.Reasons, "local_endpoint"):
			path.ErrorKind = "local_endpoint"
		case slices.Contains(provider.Reasons, "no_worker") || slices.Contains(provider.Reasons, "worker_disabled"):
			path.ErrorKind = "no_worker"
		case !provider.Configured:
			path.ErrorKind = "missing_" + strings.ToLower(provider.Platform)
		case !provider.SigningReady:
			path.ErrorKind = "signature"
		case provider.RetryAt != nil && provider.RetryAt.After(now):
			path.CooldownUntil = provider.RetryAt
			path.ErrorKind = "backoff"
		}
		if path.ErrorKind != "" {
			path.Outcome = "UNKNOWN"
		}
		routes = append(routes, probeRoute{Work: work, ConfigID: input.RequestConfigID, Revision: cfg.Revision, ShortID: input.ShortID, Original: address, Path: path})
	}
	if len(routes) == 0 {
		return nil, conflict()
	}
	return routes, nil
}

func (p *Probes) authorize(ctx context.Context, id string, in taskprotocol.ProbeAuthorization) (taskprotocol.Permit, error) {
	var permit taskprotocol.Permit
	if err := p.repo.worker(ctx, in.WorkerInput, true); err != nil {
		return permit, err
	}
	err := p.update(ctx, id, in.Platform, func(route *probeRoute) error {
		if !route.valid(in.Fence) || route.AttemptID != "" || route.Work.Method != in.Method || route.Work.URL != in.URL {
			return conflict()
		}
		deny := func(reason string) error {
			permit.Reason = reason
			route.Path.Outcome, route.Path.ErrorKind = "UNKNOWN", reason
			return nil
		}
		if !p.repo.local.Allows(in.URL) {
			return deny("mock_target")
		}
		return p.repo.transaction(ctx, func(tx pgx.Tx) error {
			if route.ShortID != "" {
				current, err := probeBlog(ctx, tx, route.ShortID)
				if noRows(err) || err == nil && current != route.Original {
					return deny("target_changed")
				}
				if err != nil {
					return err
				}
			}
			cfg, err := probeConfig(ctx, tx, route.ConfigID)
			if noRows(err) || err == nil && cfg.Revision != route.Revision {
				return deny("configuration_changed")
			}
			if err != nil {
				return err
			}
			now := p.repo.now()
			at, err := hostDeadline(ctx, tx, in.URL, now)
			if err != nil {
				return err
			}
			if at != nil {
				route.Path.CooldownUntil = at
				return deny("target_rate_limited")
			}
			var blocked bool
			if err := tx.QueryRow(ctx, `SELECT COALESCE(retry_at>$2,false) OR COALESCE(probe_until>$2,false)
                FROM operations.platform_backoff WHERE platform=$1 FOR SHARE`, in.Platform, now).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				return deny("backoff")
			}
			headers := make(http.Header)
			for name, value := range cfg.Parameters.Headers {
				headers.Set(name, value)
			}

			attempt := uuid.NewString()
			headers, _, _, err = p.signing.sign(ctx, tx, signingRequest{Purpose: "probe", ID: attempt, Platform: edgerequest.Provider(in.Platform),
				Method: in.Method, URL: in.URL, Headers: headers, IssuedAt: now})
			if err != nil {
				return deny("signature")
			}
			route.Path.HTTPStatus, route.Path.PlatformStatus = 0, 0
			route.Path.Diagnostics, route.Path.ObservedAt, route.Path.Node = nil, nil, nil
			route.Path.Consumed = false
			route.Path.UserAgent = maskedUserAgent(headers)
			route.AttemptID = attempt
			permit.ID, permit.ExpiresAt = attempt, now.Add(time.Minute)
			if route.Work.Deadline.Before(permit.ExpiresAt) {
				permit.ExpiresAt = route.Work.Deadline
			}
			permit.EdgeURL, permit.EdgeToken, err = p.repo.edgePermit(ctx, tx, in.Platform, in.Method, in.URL, headers.Get("X-HeyBlog-Proof"), now)
			if err != nil {
				return err
			}
			permit.Headers = map[string][]byte{}
			for name := range headers {
				permit.Headers[name] = []byte(headers.Get(name))
			}
			return nil
		})
	})
	if permit.Reason == "signature" {
		_ = p.signing.RecordSigningFailure(ctx, "probe", in.Platform)
	}
	return permit, err
}
