package taskcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"heyblog-api/internal/platform/httpapi"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"heyblog.local/edgerequest"
	"heyblog.local/taskprotocol"
)

// Only the executor receives this short-lived continuation on successful
// consumption. Worker lease material stays inside the API.
const activeChain = replayPrefix + "next:"

type edgeChain struct {
	RootAttempt, HostDigest, ClientScope                  string
	Headers                                               http.Header `json:",omitempty"`
	UpgradeKey                                            string
	Kind, ID, Version, Attempt, Platform, Method, Address string
	Fence                                                 taskprotocol.Fence
	Retry, Hop                                            int
	Seen                                                  []string
}

func (c edgeChain) limit() int {
	if c.Kind == "site" {
		return edgerequest.MaxRedirects
	}
	return 3
}

func chainKey(token string) string {
	d := sha256.Sum256([]byte(token))
	return replayPrefix + "grant:" + hex.EncodeToString(d[:])
}

func rememberChain(ctx context.Context, cache *redis.Client, token string, c edgeChain) error {
	if cache == nil {
		return consumeUnavailable("redis")
	}
	if c.RootAttempt == "" {
		c.RootAttempt = c.Attempt
	}
	c.HostDigest = hostDigest(c.Address)
	c.Address = addressDigest(c.Address)
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if cache.Set(ctx, chainKey(token), raw, 65*time.Second).Err() != nil {
		return consumeUnavailable("redis")
	}
	return nil
}

func addressDigest(address string) string {
	d := sha256.Sum256([]byte(address))
	return hex.EncodeToString(d[:])
}

type advanceInput struct {
	Body struct {
		URL          string `json:"url" maxLength:"8192"`
		Continuation string `json:"continuation" format:"uuid"`
		Status       int    `json:"status" enum:"301,302,303,307,308"`
		Location     string `json:"location" minLength:"1" maxLength:"8192"`
		DNSMS        int64  `json:"dnsMs,omitempty" minimum:"0" maximum:"60000"`
		AuthMS       int64  `json:"authMs,omitempty" minimum:"0" maximum:"60000"`
		FetchMS      int64  `json:"fetchMs,omitempty" minimum:"0" maximum:"60000"`
		Duration     int64  `json:"durationMs" minimum:"0" maximum:"90000"`
	}
}

func (in *advanceInput) diagnostics() *taskprotocol.Diagnostics {
	b := in.Body
	return &taskprotocol.Diagnostics{Stage: "response", DNSMS: b.DNSMS, AuthMS: b.AuthMS, FetchMS: b.FetchMS}
}

type nextPermit struct {
	URL     string            `json:"url"`
	Token   string            `json:"token"`
	Attempt string            `json:"attempt"`
	Headers map[string]string `json:"headers"`
}

func registerAdvance(api huma.API, r Routes) {
	httpapi.RegisterInternal(api, huma.Operation{OperationID: "edge-advance", Method: http.MethodPost, Path: "/api/edge/advance", MaxBodyBytes: 64 << 10, Errors: []int{401, 409, 422, 429, 503}}, func(ctx context.Context, in *advanceInput) (*output[nextPermit], error) {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if err := r.limit(ctx, "edge-advance-ip", httpapi.NativeContext(ctx).ClientIP(), 12000); err != nil {
			return nil, err
		}
		return response(r.advance(ctx, in))
	})
}

func (r Routes) advance(ctx context.Context, in *advanceInput) (nextPermit, error) {
	var out nextPermit
	var c edgeChain
	b := in.Body
	raw, err := r.Redis.GetDel(ctx, activeChain+b.Continuation).Bytes()
	if err != nil || json.Unmarshal(raw, &c) != nil || addressDigest(b.URL) != c.Address || c.Hop >= c.limit() || !isRedirect(b.Status) || b.Location == "" || strings.ContainsAny(b.Location, "\r\n") {
		return out, edgeDenied()
	}
	base, err := url.Parse(b.URL)
	if err != nil {
		return out, edgeDenied()
	}
	dest, err := base.Parse(b.Location)
	if err != nil {
		return out, edgeDenied()
	}
	dest.Fragment = ""
	next, err := edgerequest.NormalizeURL(dest.String())
	if err != nil || b.URL == next || slices.Contains(c.Seen, addressDigest(next)) {
		return out, edgeDenied()
	}
	c.Seen = append(c.Seen, c.Address)
	c.Hop++
	var p taskprotocol.Permit
	switch c.Kind {
	case "site":
		p.ID = uuid.NewString()
		endpoint, headers, e := r.Signing.SignSiteCheck(ctx, r.Redis, c.ID, c.Version, p.ID, c.Platform, next, "", c.ClientScope, false, c.Headers)
		if e != nil {
			return out, e
		}
		p.EdgeToken = endpoint.Token
		p.Headers = map[string][]byte{}
		for k := range headers {
			p.Headers[k] = []byte(headers.Get(k))
		}
	case "probe":
		if r.Probes == nil || r.WorkerToken == "" || len(b.Location) > 4096 {
			return out, edgeDenied()
		}
		err = r.Probes.report(ctx, c.ID, taskprotocol.ProbeReport{Fence: c.Fence, Platform: c.Platform, AttemptID: c.Attempt, Status: b.Status, Location: b.Location, PlatformStatus: 200, Diagnostics: in.diagnostics(), DurationMS: b.Duration})
		if err != nil {
			return out, err
		}
		p, err = r.Probes.authorize(ctx, c.ID, taskprotocol.ProbeAuthorization{Fence: c.Fence, Platform: c.Platform, Method: c.Method, URL: next})
	case "work":
		if r.WorkerToken == "" {
			return out, edgeDenied()
		}
		p, err = r.redirectTask(ctx, c, next, in)
	default:
		return out, edgeDenied()
	}
	if err != nil {
		return out, err
	}
	if p.EdgeToken == "" || p.ID == "" {
		return out, conflict()
	}
	c.Attempt, c.Address = p.ID, next
	if err = rememberChain(ctx, r.Redis, p.EdgeToken, c); err != nil {
		return out, err
	}
	// Advance only an unspent HTTP upgrade grant, retaining its original expiry.
	if c.UpgradeKey != "" {
		if err = r.Redis.SetXX(ctx, c.UpgradeKey, addressDigest(next), redis.KeepTTL).Err(); err != nil {
			return out, consumeUnavailable("redis")
		}
	}
	out = nextPermit{URL: next, Token: p.EdgeToken, Attempt: p.ID, Headers: map[string]string{}}
	for k, v := range p.Headers {
		// Fetch headers carry opaque bytes as Latin-1 code points.
		runes := make([]rune, len(v))
		for i, b := range v {
			runes[i] = rune(b)
		}
		out.Headers[k] = string(runes)
	}
	return out, nil
}

func (r Routes) redirectTask(ctx context.Context, c edgeChain, next string, in *advanceInput) (taskprotocol.Permit, error) {
	var p taskprotocol.Permit
	b := in.Body
	evaluation, err := r.Execution.Report(ctx, c.ID, taskprotocol.Report{Fence: c.Fence, AttemptID: c.Attempt, PlatformStatus: 200, Diagnostics: in.diagnostics(), Status: b.Status, Headers: map[string][]byte{"Location": []byte(b.Location)}, DurationMS: b.Duration})
	if err != nil {
		return p, err
	}
	if !evaluation.Continue {
		return p, conflict()
	}
	a := taskprotocol.Authorization{Fence: c.Fence, Platform: c.Platform, RequestKey: fmt.Sprintf("%s:%d:%d", c.Platform, c.Retry, c.Hop), URL: next, Method: c.Method, Hop: c.Hop, Retry: c.Retry, ParentID: c.Attempt}
	for {
		p, err = r.Signing.Permit(ctx, c.ID, a)
		if err != nil {
			return p, err
		}
		if p.Reason != "request_interval" || p.RetryAt == nil {
			break
		}
		if deadline, ok := ctx.Deadline(); ok && !p.RetryAt.Before(deadline) {
			return p, conflict()
		}
		select {
		case <-ctx.Done():
			return p, ctx.Err()
		case <-time.After(time.Until(*p.RetryAt)):
		}
	}
	if p.EdgeToken == "" {
		return p, conflict()
	}
	return p, r.Repository.Sent(ctx, c.ID, Send{Fence: c.Fence, AttemptID: p.ID})
}
