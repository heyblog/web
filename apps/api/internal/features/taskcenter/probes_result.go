package taskcenter

import (
	"context"
	"net/url"

	"github.com/jackc/pgx/v5"
	"heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"
	"heyblog.local/taskprotocol/retry"
)

func (p *Probes) report(ctx context.Context, id string, in taskprotocol.ProbeReport) error {
	return p.update(ctx, id, in.Platform, func(r *probeRoute) error {
		if !r.valid(in.Fence) || r.AttemptID != in.AttemptID {
			return conflict()
		}
		path := &r.Path
		if in.AttemptID == "" {
			if in.Reason == "" || in.Status != 0 || in.PlatformStatus != 0 {
				return conflict()
			}
			path.Outcome, path.ErrorKind = "UNKNOWN", in.Reason
			return nil
		}
		r.AttemptID = ""
		now := p.repo.now()
		path.ObservedAt = &now
		path.Diagnostics = in.Diagnostics
		path.Consumed = p.repo.consumed(ctx, in.AttemptID, in.Diagnostics)
		path.Requests++
		path.HTTPStatus, path.PlatformStatus = in.Status, in.PlatformStatus
		path.DurationMS += in.DurationMS
		if p.repo.local != nil && (in.Transport == "mock" || in.Transport == "live") {
			path.Node = map[string]string{"transport": in.Transport}
		}
		if in.Platform == "CF" && in.Colo != "" {
			path.Node = map[string]string{"colo": in.Colo}
		}
		status := in.Status
		if in.PlatformStatus != 200 {
			status = in.PlatformStatus
		}
		if wait := retry.Cooldown(status, in.RetryAfter, now, 1); wait > 0 {
			until := now.Add(wait).UTC()
			path.CooldownUntil = &until
			if err := p.repo.transaction(ctx, func(tx pgx.Tx) error {
				if in.PlatformStatus != 200 {
					return updatePlatform(ctx, tx, in.Platform, in.AttemptID, "platform_rate_limited", now, &until)
				}
				var err error
				path.CooldownUntil, err = limitHost(ctx, tx, r.Work.URL, until)
				return err
			}); err != nil {
				return err
			}
		}
		switch {
		case in.Diagnostics != nil && in.Diagnostics.Challenge != "":
			path.Outcome, path.ErrorKind = "UNKNOWN", "challenge"
		case path.CooldownUntil != nil && in.PlatformStatus == 200:
			path.Outcome, path.ErrorKind = "UNKNOWN", "target_rate_limited"
		case in.Reason == "incomplete_redirect" || in.Reason == "target" || in.Reason == "target_network" || in.Reason == "target_timeout":
			path.Outcome, path.ErrorKind = "FAIL", in.Reason
		case in.Reason != "":
			path.Outcome, path.ErrorKind = "UNKNOWN", in.Reason
		case in.PlatformStatus != 200 || in.Status < 100:
			path.Outcome, path.ErrorKind = "UNKNOWN", "platform"
		case isRedirect(in.Status):
			r.redirect(in.Location)
		case in.Status >= 200 && in.Status < 400:
			path.Outcome = "OK"
		default:
			path.Outcome, path.ErrorKind = "FAIL", "target_http"
		}
		return nil
	})
}

func (r *probeRoute) redirect(location string) {
	if location == "" || len(r.Path.Redirects) >= r.Work.MaxRedirects {
		r.Path.Outcome, r.Path.ErrorKind = "FAIL", "incomplete_redirect"
		return
	}
	r.Path.Outcome, r.Path.ErrorKind = "UNKNOWN", "security"
	current, err := url.Parse(r.Work.URL)
	if err != nil {
		return
	}
	target, err := current.Parse(location)
	if err != nil {
		return
	}
	target.Fragment = ""
	address, err := probeAddress(target.String())
	if err != nil {
		return
	}
	next, err := url.Parse(address)
	if err != nil || r.Work.SameOrigin && (current.Scheme != next.Scheme || current.Host != next.Host) {
		return
	}
	if edgerequest.TrailingSlashOnly(r.Work.URL, address) {
		r.Path.IgnoredRedirects = append(r.Path.IgnoredRedirects, len(r.Path.Redirects))
	}
	r.Work.URL = address
	r.Path.Redirects = append(r.Path.Redirects, next.Scheme+"://"+next.Host)
	r.Path.Outcome, r.Path.ErrorKind = "", ""
}
