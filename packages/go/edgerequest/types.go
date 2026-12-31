// Package edgerequest owns bounded, independently authorized Edge requests.
package edgerequest

import (
	"context"
	"net/http"
	"time"
)

type Provider string

const (
	Cloudflare Provider = "CF"
	EdgeOne    Provider = "EO"
)

type Kind string

const (
	Target    Kind = "target"
	Platform  Kind = "platform"
	Security  Kind = "security"
	Signature Kind = "signature"
	Backoff   Kind = "backoff"
	DNS       Kind = "resolver"
	Cancelled Kind = "cancelled"
)

type Error struct {
	Kind  Kind
	Cause error
}

func (e *Error) Error() string { return "edge request: " + string(e.Kind) }
func (e *Error) Unwrap() error { return e.Cause }

type Endpoint struct {
	URL   string
	Token string
}
type Authorizer interface {
	Authorize(context.Context, Provider, string, string, http.Header) (http.Header, error)
}
type Config struct {
	// TransportAllowance adds time for the caller-to-Edge round trip only.
	// Zero preserves the original inclusive request timeout.
	TransportAllowance time.Duration
	Endpoints          map[Provider]Endpoint
	EndpointResolver   func(Provider) (Endpoint, bool)
	Authorizer         Authorizer
	BeforeDispatch     func(context.Context, Provider) error
	Record             func(context.Context, Observation) error
	HTTPClient         *http.Client
}
type Observation struct {
	Attempt      string
	Intermediate bool
	URL          string
	Method       string
	Platform     Provider
	Result       Result
	Error        Kind
	Reason       string
}
type Client struct{ config Config }
type Request struct {
	URL          string
	Method       string
	Platform     Provider
	Headers      http.Header
	MaxBytes     int64
	Timeout      time.Duration
	StatusOnly   bool
	MaxRedirects int
	SameOrigin   bool
}

// Diagnostics records observed milestones only. A transport write cannot prove
// that a provider, CDN or origin received the request.
type Diagnostics struct {
	Stage          string `json:"stage,omitempty"`
	Challenge      string `json:"challenge,omitempty"`
	Confidence     string `json:"confidence,omitempty"`
	TransportStage string `json:"transport_stage,omitempty"`
	DNSMS          int64  `json:"dns_ms,omitempty"`
	AuthMS         int64  `json:"auth_ms,omitempty"`
	FetchMS        int64  `json:"fetch_ms,omitempty"`
	TransportMS    int64  `json:"transport_ms,omitempty"`
}

type Result struct {
	Diagnostics    Diagnostics
	DNSStage       string
	Diagnostic     string
	PlatformStatus int
	Status         int
	Headers        http.Header
	Body           []byte
	Platform       Provider
	Node           map[string]string
	Requests       int
	Redirects      []string
	Duration       time.Duration
	FinalURL       string
}
type wireRequest struct {
	StatusOnly     bool              `json:"statusOnly,omitempty"`
	URL            string            `json:"url"`
	Method         string            `json:"method"`
	Platform       Provider          `json:"platform"`
	Headers        map[string]string `json:"headers"`
	HeaderEncoding string            `json:"headerEncoding"`
	MaxBytes       int64             `json:"maxBytes"`
	TimeoutMS      int64             `json:"timeoutMs"`
	MaxRedirects   int               `json:"maxRedirects"`
	SameOrigin     bool              `json:"sameOrigin"`
}
type wireHop struct {
	Stage      string `json:"stage,omitempty"`
	DNSMS      int64  `json:"dnsMs,omitempty"`
	AuthMS     int64  `json:"authMs,omitempty"`
	FetchMS    int64  `json:"fetchMs,omitempty"`
	URL        string `json:"url"`
	Status     int    `json:"status"`
	Location   string `json:"location,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"durationMs"`
	Challenge  bool   `json:"challenge,omitempty"`
	RetryAfter string `json:"retryAfter,omitempty"`
}
type wireResponse struct {
	Preflight      bool              `json:"-"`
	Mitigation     *wireMitigation   `json:"mitigation,omitempty"`
	DNSStage       string            `json:"dnsStage,omitempty"`
	Hops           []wireHop         `json:"hops,omitempty"`
	Attempt        string            `json:"attempt,omitempty"`
	FinalURL       string            `json:"finalUrl,omitempty"`
	PlatformStatus int               `json:"-"`
	Status         int               `json:"status"`
	Headers        map[string]string `json:"headers"`
	Body           []byte            `json:"body"`
	Node           map[string]string `json:"node"`
	Error          string            `json:"error,omitempty"`
}

type wireMitigation struct {
	Provider   string `json:"provider"`
	Confidence string `json:"confidence"`
}
