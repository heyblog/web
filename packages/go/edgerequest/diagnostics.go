package edgerequest

import (
	"context"
	"net/http/httptrace"
	"sync/atomic"
)

// Trace only milestones on the caller-to-Edge connection. The hooks may run
// concurrently, including after cancellation. Never capture hosts or IPs.
func traceTransport(ctx context.Context) (context.Context, func() string) {
	var reached atomic.Uint32
	mark := func(stage uint32) {
		for prev := reached.Load(); prev < stage; prev = reached.Load() {
			if reached.CompareAndSwap(prev, stage) {
				break
			}
		}
	}
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { mark(1) },
		ConnectStart:      func(_, _ string) { mark(2) },
		TLSHandshakeStart: func() { mark(3) },
		GotConn:           func(httptrace.GotConnInfo) { mark(4) },
		WroteRequest: func(w httptrace.WroteRequestInfo) {
			if w.Err == nil {
				mark(5)
			}
		},
		GotFirstResponseByte: func() { mark(6) },
	}
	return httptrace.WithClientTrace(ctx, trace), func() string {
		return [...]string{"", "dns", "connect", "tls", "connected", "wrote_request", "first_byte"}[reached.Load()]
	}
}

func (h wireHop) diagnostics() (Diagnostics, bool) {
	d := Diagnostics{Stage: h.Stage, DNSMS: h.DNSMS, AuthMS: h.AuthMS, FetchMS: h.FetchMS}
	for _, ms := range []int64{h.DNSMS, h.AuthMS, h.FetchMS} {
		if ms < 0 || ms > 60000 {
			return Diagnostics{}, false
		}
	}
	switch h.Stage {
	case "":
		// Legacy executors provided status but no timings.
		if h.Status > 0 {
			d.Stage = "response"
		}
	case "preflight", "dns", "fetch":
		if h.Status != 0 {
			return Diagnostics{}, false
		}
	case "response", "redirect_auth":
		if h.Status < 100 || h.Status > 599 || h.Stage == "redirect_auth" && !isRedirect(h.Status) {
			return Diagnostics{}, false
		}
	default:
		return Diagnostics{}, false
	}
	return d, true
}

func (d *Diagnostics) setMitigation(m *wireMitigation) bool {
	if m == nil {
		return true
	}
	if d.Stage != "response" || (m.Confidence != "confirmed" && m.Confidence != "suspected") {
		return false
	}
	switch m.Provider {
	case "cloudflare", "aws", "edgeone", "aliyun", "vercel":
	case "generic":
		if m.Confidence != "suspected" {
			return false
		}
	default:
		return false
	}
	d.Challenge, d.Confidence = m.Provider, m.Confidence
	return true
}
