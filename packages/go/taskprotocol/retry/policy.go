// Package retry defines the retry delay shared by task execution and site inspection.
package retry

import (
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Policy struct {
	Strategy      string `json:"retry_strategy"`
	BaseDelayMS   int    `json:"retry_base_delay_ms"`
	MaxDelayMS    int    `json:"retry_max_delay_ms"`
	BackoffFactor int    `json:"backoff_factor"`
	JitterRatio   int    `json:"jitter_ratio"`
}

func Default() Policy {
	return Policy{Strategy: "exponential", BaseDelayMS: 1000, MaxDelayMS: 10000, BackoffFactor: 2}
}

func (p Policy) Valid() bool {
	return (p.Strategy == "fixed" || p.Strategy == "exponential") &&
		p.BaseDelayMS >= 0 && p.BaseDelayMS <= p.MaxDelayMS && p.MaxDelayMS <= 60000 &&
		p.BackoffFactor >= 1 && p.BackoffFactor <= 5 && p.JitterRatio >= 0 && p.JitterRatio <= 50
}

// Delay takes the one-based retry number. Sample once and persist the
// resulting deadline so an interrupted execution never rolls new jitter.
func (p Policy) Delay(attempt int) time.Duration {
	if attempt < 1 || !p.Valid() {
		return 0
	}
	ms := p.BaseDelayMS
	if p.Strategy == "exponential" && ms > 0 && p.BackoffFactor > 1 {
		for i := 1; i < attempt && ms < p.MaxDelayMS; i++ {
			ms = min(p.MaxDelayMS, ms*p.BackoffFactor)
		}
	}
	if width := ms * p.JitterRatio / 100; width > 0 {
		ms += rand.IntN(2*width+1) - width // #nosec G404 -- scheduling jitter only.
	}
	return time.Duration(min(ms, p.MaxDelayMS)) * time.Millisecond
}

// After parses both HTTP Retry-After formats. The caller's execution
// deadline still applies when the server asks for a longer delay.
func After(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, at.Sub(now))
	}
	return 0
}
