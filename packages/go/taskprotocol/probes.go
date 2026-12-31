package taskprotocol

import "time"

// ProbeWork is a single diagnostic route. Headers are issued for each authorized hop
// by the API and never travel with the claim or the diagnostic result.
type ProbeWork struct {
	ID                        string    `json:"id"`
	Token                     string    `json:"token"`
	Platform                  string    `json:"platform"`
	Method                    string    `json:"method"`
	URL                       string    `json:"url"`
	TransportAllowanceSeconds *int      `json:"transport_allowance_seconds,omitempty" minimum:"1" maximum:"15"`
	TimeoutSeconds            int       `json:"timeout_seconds"`
	MaxRedirects              int       `json:"max_redirects"`
	SameOrigin                bool      `json:"same_origin"`
	Deadline                  time.Time `json:"deadline"`
}

type ProbeAuthorization struct {
	Fence
	Platform string `json:"platform" enum:"CF,EO"`
	Method   string `json:"method" enum:"GET,HEAD"`
	URL      string `json:"url" maxLength:"4096"`
}

// ProbeReport carries only the fields needed to decide the next hop or display
// the result. The API never receives a target body or arbitrary response headers.
type ProbeReport struct {
	RetryAfter  string       `json:"retry_after,omitempty" maxLength:"8192"`
	Diagnostics *Diagnostics `json:"diagnostics,omitempty"`
	Fence
	Platform       string `json:"platform" enum:"CF,EO"`
	AttemptID      string `json:"attempt_id,omitempty" format:"uuid"`
	Status         int    `json:"status" minimum:"0" maximum:"599"`
	PlatformStatus int    `json:"platform_status" minimum:"0" maximum:"599"`
	DurationMS     int64  `json:"duration_ms" minimum:"0"`
	Location       string `json:"location,omitempty" maxLength:"4096"`
	Transport      string `json:"transport,omitempty" enum:"mock,live"`
	Colo           string `json:"colo,omitempty" pattern:"^[A-Z0-9]{3,6}$"`
	Reason         string `json:"reason" enum:",target,target_network,target_timeout,incomplete_redirect,response_limit,platform,platform_auth,platform_unavailable,dns_timeout,dns_nonpublic,dns_not_found,platform_rate_limited,platform_timeout,platform_exhausted,unknown_delivery,security,resolver,cancelled,interrupted"`
}
