package retry

import (
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const MaxRetries = 5

// HTTPRetry applies only to a verified final target response. The caller
// enforces the shared attempt budget, challenge and delivery constraints.
func HTTPRetry(status, used int) bool {
	switch status {
	case 401, 407, 451, 501, 505:
		return false
	case 408, 425, 429, 500, 502, 503, 504, 520, 521, 522, 523, 524:
		return true
	default:
		return status >= 400 && status <= 599 && used == 0
	}
}

// SafetyDelay never rounds a server deadline down or wraps a large delta.
func SafetyDelay(wait time.Duration) time.Duration {
	wait = max(0, wait)
	margin := min(30*time.Second, max(2*time.Second, wait/10))
	return min(wait, time.Duration(math.MaxInt64)-margin) + margin
}

func after(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value != "" && strings.Trim(value, "0123456789") == "" {
		seconds, err := strconv.ParseUint(value, 10, 64)
		if err != nil || seconds > math.MaxInt64/uint64(time.Second) {
			return math.MaxInt64, true
		}
		return time.Duration(seconds) * time.Second, true
	}
	at, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	return max(0, at.Sub(now)), true
}

// Cooldown returns zero for responses without a rate-limit indication.
// Attempt is one-based. The sampled deadline must be persisted by the caller.
func Cooldown(status int, value string, now time.Time, attempt int) time.Duration {
	if status != 429 && status != 503 {
		return 0
	}
	if wait, ok := after(value, now); ok {
		return SafetyDelay(wait)
	}
	if status != 429 {
		return 0
	}
	wait := 30 * time.Second << min(4, max(0, attempt-1))
	return wait + time.Duration(rand.Int64N(int64(wait/20)+1)) // #nosec G404 -- scheduling jitter only.
}
