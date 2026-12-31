package taskprotocol

import (
	"time"
)

// Conflict codes distinguish a lost live registration from an incompatible worker.
const (
	CodeWorkerRegistrationLost = "worker_registration_lost"
	CodeWorkerProtocolMismatch = "worker_protocol_mismatch"
)

type Instance struct {
	Platforms  []string `json:"platforms,omitempty" maxItems:"2" uniqueItems:"true"`
	InstanceID string   `json:"instance_id" format:"uuid"`
	Protocol   int      `json:"protocol"`
	Version    string   `json:"version" maxLength:"120"`
}

type Worker struct {
	Instance
	RegisteredAt time.Time `json:"registered_at"`
	HeartbeatAt  time.Time `json:"heartbeat_at"`
	Draining     bool      `json:"draining"`
	Online       bool      `json:"online"`
	Active       int       `json:"active"`
}

type WorkerInput struct {
	Platforms  []string `json:"platforms,omitempty" maxItems:"2" uniqueItems:"true"`
	InstanceID string   `json:"instance_id" format:"uuid"`
	Protocol   int      `json:"protocol"`
}

type Fence struct {
	WorkerInput
	Token string `json:"token" format:"uuid"`
}

// Diagnostics contains observations only. It carries no request data, addresses or provider payloads.
type Diagnostics struct {
	Stage          string `json:"stage,omitempty" enum:"preflight,dns,fetch,response,redirect_auth"`
	Challenge      string `json:"challenge,omitempty" enum:"cloudflare,aws,edgeone,aliyun,vercel,generic"`
	Confidence     string `json:"confidence,omitempty" enum:"confirmed,suspected"`
	TransportStage string `json:"transport_stage,omitempty" enum:"dns,connect,tls,connected,wrote_request,first_byte,response"`
	DNSStage       string `json:"dns_stage,omitempty" enum:"request,http,read,format,answer"`
	DNSMS          int64  `json:"dns_ms,omitempty" minimum:"0" maximum:"90000"`
	AuthMS         int64  `json:"auth_ms,omitempty" minimum:"0" maximum:"90000"`
	FetchMS        int64  `json:"fetch_ms,omitempty" minimum:"0" maximum:"90000"`
	TransportMS    int64  `json:"transport_ms,omitempty" minimum:"0" maximum:"90000"`
}

type PathResult struct {
	Diagnostics   *Diagnostics `json:"diagnostics,omitempty"`
	Consumed      bool         `json:"consumed,omitempty"`
	CooldownUntil *time.Time   `json:"cooldown_until,omitempty"`

	UserAgent      string `json:"user_agent,omitempty"`
	Platform       string `json:"platform"`
	Outcome        string `json:"outcome"`
	PlatformStatus int    `json:"platform_status,omitempty"`
	HTTPStatus     int    `json:"http_status"`
	ErrorKind      string `json:"error_kind,omitempty"`
	Requests       int    `json:"requests"`
	DurationMS     int64  `json:"duration_ms"`
	// IgnoredRedirects holds zero-based indices in the unfiltered hop list.
	IgnoredRedirects []int             `json:"ignored_redirects,omitempty"`
	Redirects        []string          `json:"redirects"`
	Node             map[string]string `json:"node"`
	ObservedAt       *time.Time        `json:"observed_at"`
}

type ExecutionResult struct {
	Paths         []PathResult `json:"paths"`
	Fallback      bool         `json:"fallback"`
	BusinessValid bool         `json:"business_valid"`
}

type PathProgress struct {
	// PriorAttempts carries backoff across a rate limit that required a fresh sample.
	PriorAttempts int         `json:"prior_attempts,omitempty"`
	RetryLimit    *int        `json:"retry_limit,omitempty" minimum:"0" maximum:"5"`
	RetryAt       *time.Time  `json:"retry_at,omitempty"`
	Attempts      int         `json:"attempts"`
	Done          bool        `json:"done"`
	Valid         bool        `json:"valid"`
	Path          PathResult  `json:"path"`
	Pending       *PendingHop `json:"pending,omitempty"`
}

// Retries bounds one route within the shared run configuration.
func (p PathProgress) Retries(configured int) int {
	if p.RetryLimit != nil {
		return min(configured, *p.RetryLimit)
	}
	return configured
}

type PendingHop struct {
	URL      string `json:"url"`
	Retry    int    `json:"retry"`
	Hop      int    `json:"hop"`
	ParentID string `json:"parent_id"`
}

type Work struct {
	ID              string                  `json:"id"`
	RunID           string                  `json:"run_id"`
	Kind            string                  `json:"kind"`
	Address         string                  `json:"address"`
	Token           string                  `json:"token"`
	LeaseUntil      time.Time               `json:"lease_until"`
	SampleStartedAt *time.Time              `json:"sample_started_at"`
	Configuration   Configuration           `json:"configuration"`
	Route           []string                `json:"route"`
	Progress        map[string]PathProgress `json:"progress"`
	Headers         map[string]string       `json:"headers"`
	MaxBytes        int64                   `json:"max_bytes"`
	SameOrigin      bool                    `json:"same_origin"`
}

type DueSchedule struct {
	ID            string        `json:"id"`
	Revision      int           `json:"revision"`
	At            time.Time     `json:"at"`
	Configuration Configuration `json:"configuration"`
}

type Due struct {
	ServerTime time.Time     `json:"server_time"`
	Schedules  []DueSchedule `json:"schedules"`
}

type Dispatch struct {
	WorkerInput
	ID       string    `json:"id" format:"uuid"`
	Revision int       `json:"revision"`
	At       time.Time `json:"at"`
	NextAt   time.Time `json:"next_at"`
}

type Authorization struct {
	Fence
	RequestKey string `json:"request_key" minLength:"1" maxLength:"120"`
	Platform   string `json:"platform" enum:"CF,EO"`
	URL        string `json:"url" maxLength:"16384"`
	Method     string `json:"method" enum:"GET,HEAD"`
	Retry      int    `json:"retry" minimum:"0" maximum:"5"`
	Hop        int    `json:"hop" minimum:"0" maximum:"3"`
	ParentID   string `json:"parent_id"`
}

type Permit struct {
	ID        string            `json:"id"`
	Headers   map[string][]byte `json:"headers"`
	ExpiresAt time.Time         `json:"expires_at"`
	RetryAt   *time.Time        `json:"retry_at"`
	Reason    string            `json:"reason"`
	EdgeURL   string            `json:"edge_url,omitempty"`
	EdgeToken string            `json:"edge_token,omitempty"`
}

type Report struct {
	Diagnostics *Diagnostics `json:"diagnostics,omitempty"`
	Fence
	AttemptID      string            `json:"attempt_id" format:"uuid"`
	PlatformStatus int               `json:"platform_status,omitempty" minimum:"0" maximum:"599"`
	Reason         string            `json:"reason,omitempty" enum:"resolver,target_network,target_timeout,incomplete_redirect,response_limit,platform,platform_auth,platform_unavailable,dns_timeout,dns_nonpublic,dns_not_found,platform_rate_limited,platform_timeout,security,unknown_delivery"`
	Status         int               `json:"status" minimum:"0" maximum:"599"`
	Headers        map[string][]byte `json:"headers"`
	Body           []byte            `json:"body"`
	ErrorKind      string            `json:"error_kind" enum:",target,platform,security,signature,cancelled,resolver,backoff"`
	DurationMS     int64             `json:"duration_ms" minimum:"0"`
	Node           map[string]string `json:"node"`
}

type Evaluation struct {
	Valid    bool          `json:"valid"`
	Continue bool          `json:"continue"`
	Reason   string        `json:"reason"`
	Progress *PathProgress `json:"progress"`
}

type Finish struct {
	Fence
	Reason   string         `json:"reason" enum:",cancelled,interrupted,round_expired"`
	Failures []RouteFailure `json:"failures,omitempty" maxItems:"2"`
}

// A route can stop before any receipt exists, independently of the other route.
type RouteFailure struct {
	Platform string `json:"platform" enum:"EO,CF"`
	Failure  string `json:"failure" enum:"platform_unconfigured,authorization_unavailable,authorization_denied,signature,security,resolver,cancelled,unknown_delivery,platform,platform_timeout,incomplete_redirect"`
}
