package edgerequest

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

// MaxRedirects bounds a single Edge request chain.
const MaxRedirects = 10

func New(config Config) *Client {
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{}
	}
	// Edge service redirects must never carry its bearer token to another host.
	client := *config.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	config.HTTPClient = &client
	return &Client{config: config}
}
func (c *Client) Execute(ctx context.Context, request Request) (result Result, err error) {
	result.Platform = request.Platform
	endpoint, configured := c.config.Endpoints[request.Platform]
	if c.config.EndpointResolver != nil {
		endpoint, configured = c.config.EndpointResolver(request.Platform)
	}
	if (!configured || endpoint.URL == "" || endpoint.Token == "") && c.config.EndpointResolver == nil {
		return result, &Error{Kind: Platform, Cause: errors.New("edge platform is not configured")}
	}
	if request.Method != "GET" && request.Method != "HEAD" || request.MaxBytes < 1 || request.MaxBytes > 4<<20 || request.Timeout < time.Millisecond || request.Timeout > 60*time.Second || request.MaxRedirects < 0 || request.MaxRedirects > MaxRedirects || (request.Platform != Cloudflare && request.Platform != EdgeOne) {
		return result, &Error{Kind: Security, Cause: errors.New("invalid request limits")}
	}
	started := time.Now()
	defer func() { result.Duration = time.Since(started) }()
	// Authorization can wait for task pacing. Keep that wait inside the total
	// operation deadline, but outside the cumulative DNS/transport budget.
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return result, &Error{Kind: Cancelled, Cause: ctx.Err()}
	}
	target, err := canonicalTarget(request.URL)
	if err != nil {
		return result, err
	}
	if ip, e := netip.ParseAddr(target.Hostname()); e == nil && !PublicIP(ip) {
		return result, &Error{Kind: Security}
	}
	current := target.String()
	headers, err := SafeHeaders(request.Headers)
	if err != nil {
		return result, err
	}
	if c.config.Authorizer == nil {
		return result, &Error{Kind: Signature, Cause: errors.New("request authorizer is unavailable")}
	}
	headers, err = c.config.Authorizer.Authorize(ctx, request.Platform, request.Method, current, headers)
	if err != nil {
		if ctx.Err() != nil {
			return result, &Error{Kind: Cancelled, Cause: ctx.Err()}
		}
		var failure *Error
		if errors.As(err, &failure) {
			return result, err
		}
		return result, &Error{Kind: Signature, Cause: err}
	}
	headers, err = SafeHeaders(headers)
	if err != nil {
		return result, err
	}
	if c.config.BeforeDispatch != nil {
		if err := c.config.BeforeDispatch(ctx, request.Platform); err != nil {
			var failure *Error
			if errors.As(err, &failure) {
				return result, err
			}
			return result, &Error{Kind: Backoff, Cause: err}
		}
	}
	allowance := c.config.TransportAllowance
	if allowance < 0 || allowance > 30*time.Second {
		return result, &Error{Kind: Security, Cause: errors.New("invalid transport allowance")}
	}
	network, finish := context.WithTimeout(ctx, request.Timeout+allowance)
	if err := network.Err(); err != nil {
		finish()
		return result, &Error{Kind: Cancelled, Cause: err}
	}
	deadline, _ := network.Deadline()
	remaining := time.Until(deadline)
	// The Edge timer starts after service transport and request parsing. Leave
	// bounded return time for its explicit target_timeout result; transport
	// expiry itself remains indeterminate and never establishes target failure.
	returnAllowance := min(250*time.Millisecond, remaining/4)
	targetTimeoutMS := max(int64(1), (remaining - returnAllowance).Milliseconds())
	if allowance > 0 {
		targetTimeoutMS = min(request.Timeout.Milliseconds(), targetTimeoutMS)
	}
	wire := wireRequest{StatusOnly: request.StatusOnly, URL: current, Method: request.Method, Platform: request.Platform, Headers: map[string]string{}, MaxBytes: request.MaxBytes, TimeoutMS: targetTimeoutMS, MaxRedirects: request.MaxRedirects, SameOrigin: request.SameOrigin}
	for name, values := range headers {
		wire.Headers[name] = values[0]
	}
	result.Requests++
	sent := time.Now()
	traced, stage := traceTransport(network)
	response, err := c.dispatch(traced, wire)
	elapsed := time.Since(sent)
	result.Diagnostics.TransportMS = elapsed.Milliseconds()
	result.Diagnostics.TransportStage = stage()
	if response.PlatformStatus > 0 {
		result.Diagnostics.TransportStage = "response"
	}
	result.PlatformStatus = response.PlatformStatus
	finish()
	return c.receive(ctx, request, target, response, result, err, elapsed)
}

// Validate the evidence before exposing any of it. Edge already authorized,
// executed and (for background jobs) reported every intermediate hop.
func (c *Client) receive(ctx context.Context, req Request, origin *url.URL, w wireResponse, result Result, dispatchErr error, elapsed time.Duration) (Result, error) {
	hops := w.Hops
	if len(hops) == 0 {
		hops = []wireHop{{URL: origin.String(), Status: w.Status, DurationMS: elapsed.Milliseconds()}}
	}
	if len(hops) > req.MaxRedirects+1 {
		return result, &Error{Kind: Security}
	}
	expected := origin.String()
	seen := map[string]bool{}
	observations := make([]Observation, 0, len(hops))
	for i, h := range hops {
		last := i == len(hops)-1
		diagnostics, ok := h.diagnostics()
		if !ok || h.URL != expected || seen[h.URL] || h.DurationMS < 0 || h.DurationMS > 90000 {
			return result, &Error{Kind: Security}
		}
		seen[h.URL] = true
		o := Observation{URL: h.URL, Platform: req.Platform, Method: req.Method, Intermediate: !last,
			Result: Result{Diagnostics: diagnostics, Platform: req.Platform, FinalURL: h.URL, Status: h.Status, Headers: make(http.Header), Node: w.Node, PlatformStatus: w.PlatformStatus, Duration: time.Duration(h.DurationMS) * time.Millisecond}}
		if !last {
			if h.Error != "" || h.Challenge || h.Location == "" || !isRedirect(h.Status) {
				return result, &Error{Kind: Security}
			}
			location, e := decodeHeaderBytes(h.Location)
			if e != nil {
				return result, e
			}
			o.Result.Headers.Set("Location", location)
			if h.RetryAfter != "" {
				o.Result.Headers.Set("Retry-After", h.RetryAfter)
			}
			base, e := url.Parse(h.URL)
			if e != nil {
				return result, &Error{Kind: Security}
			}
			next, e := base.Parse(location)
			if e != nil {
				return result, &Error{Kind: Security}
			}
			next.Fragment = ""
			canonical, e := canonicalTarget(next.String())
			if e != nil || req.SameOrigin && (canonical.Scheme != origin.Scheme || canonical.Host != origin.Host) {
				return result, &Error{Kind: Security}
			}
			if ip, e := netip.ParseAddr(canonical.Hostname()); e == nil && !PublicIP(ip) {
				return result, &Error{Kind: Security}
			}
			expected = canonical.String()
			result.Redirects = append(result.Redirects, expected)
		} else {
			if len(w.Hops) > 0 && (w.FinalURL != h.URL || h.Error != w.Error || w.Error == "" && w.Status != h.Status) {
				return result, &Error{Kind: Platform}
			}
			o.Attempt = w.Attempt
			o.Result.Body = w.Body
			for name, value := range w.Headers {
				o.Result.Headers.Set(name, value)
			}
			d := &o.Result.Diagnostics
			d.TransportMS, d.TransportStage = result.Diagnostics.TransportMS, result.Diagnostics.TransportStage
			if w.Preflight {
				d.Stage = "preflight"
			}
			if !d.setMitigation(w.Mitigation) || w.Mitigation != nil && (dispatchErr != nil || !req.StatusOnly || !h.Challenge) {
				return result, &Error{Kind: Platform}
			}
			if d.Challenge == "" && d.Stage == "response" && o.Result.Headers.Get("Cf-Mitigated") == "challenge" {
				d.Challenge, d.Confidence = "cloudflare", "confirmed"
			}
			if dispatchErr == nil && isRedirect(w.Status) && (!req.StatusOnly || d.Challenge == "") {
				// An incomplete or legacy redirect must never be followed by the caller.
				dispatchErr = &Error{Kind: Security}
			}
			var failure *Error
			if errors.As(dispatchErr, &failure) {
				o.Error = failure.Kind
				o.Reason = observationReason(w, failure)
				if failure.Kind == DNS {
					o.Reason = string(DNS)
					o.Result.Diagnostic = w.Error
					if w.Error == "resolver" {
						switch w.DNSStage {
						case "request", "read", "format", "http", "answer":
							o.Result.DNSStage = w.DNSStage
						}
					}
				}
				if w.Error == "redirect" || w.Error == "incomplete_redirect" {
					o.Result.Diagnostic = "redirect"
				}
				if w.Error == "redirect" {
					o.Reason = "security"
				}
				if len(w.Hops) > 0 && (w.Error == "redirect" || w.Error == "incomplete_redirect" || w.Error == "platform") {
					o.Result.Status = h.Status
					if h.Location != "" {
						o.Result.Headers.Set("Location", h.Location)
					}
				}
			}
			result.Status, result.Body, result.Node, result.FinalURL, result.Headers = w.Status, w.Body, w.Node, h.URL, o.Result.Headers
			result.Diagnostics = *d
			result.Diagnostic, result.DNSStage = o.Result.Diagnostic, o.Result.DNSStage
		}
		observations = append(observations, o)
	}
	result.Requests = len(hops)
	if c.config.Record != nil {
		for _, o := range observations {
			if err := c.config.Record(ctx, o); err != nil {
				return result, &Error{Kind: Platform, Cause: err}
			}
		}
	}
	return result, dispatchErr
}

func isRedirect(status int) bool {
	switch status {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}
