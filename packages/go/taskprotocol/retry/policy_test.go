package retry

import (
	"net/http"
	"testing"
	"time"
)

func TestDelay(t *testing.T) {
	p := Default()
	if p.Delay(1) != time.Second || p.Delay(2) != 2*time.Second {
		t.Fatal("legacy timing changed")
	}
	p.Strategy = "fixed"
	if p.Delay(2) != time.Second {
		t.Fatal("fixed delay changed")
	}
	p.Strategy = "exponential"
	p.BackoffFactor = 5
	p.MaxDelayMS = 2500
	if p.Delay(2) != 2500*time.Millisecond {
		t.Fatal("exceeded cap")
	}
	p.JitterRatio = 20
	for range 500 {
		if d := p.Delay(2); d < 2*time.Second || d > 2500*time.Millisecond {
			t.Fatalf("jittered delay %v out of bounds", d)
		}
	}
	p.BaseDelayMS = 0
	if !p.Valid() || p.Delay(2) != 0 {
		t.Fatal("zero delay rejected")
	}
	p.BaseDelayMS = 2501
	if p.Valid() {
		t.Fatal("accepted invalid delay")
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for raw, want := range map[string]time.Duration{"3": 3 * time.Second, now.Add(2 * time.Second).Format(http.TimeFormat): 2 * time.Second, now.Add(-time.Minute).Format(http.TimeFormat): 0, "-3": 0, "invalid": 0} {
		if actual := After(raw, now); actual != want {
			t.Errorf("After(%q)=%v, want %v", raw, actual, want)
		}
	}
}

func TestHTTPConfirmation(t *testing.T) {
	for _, s := range []int{401, 407, 451, 501, 505, 200, 302} {
		if HTTPRetry(s, 0) {
			t.Fatal(s)
		}
	}
	for _, s := range []int{400, 403, 404, 405, 410, 526} {
		if !HTTPRetry(s, 0) || HTTPRetry(s, 1) {
			t.Fatal(s)
		}
	}
	for _, s := range []int{408, 425, 429, 500, 502, 503, 504, 520, 521, 522, 523, 524} {
		if !HTTPRetry(s, 4) {
			t.Fatal(s)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, s := range []int{429, 503} {
		for value, want := range map[string]time.Duration{"0": 2, "10": 12, "60": 66, "3600": 3630, now.Add(30 * time.Second).Format(http.TimeFormat): 33} {
			if got := Cooldown(s, value, now, 1); got != want*time.Second {
				t.Fatal(value, got)
			}
		}
	}
	for i, seconds := range []time.Duration{30, 60, 120, 240, 480} {
		wait := Cooldown(429, "invalid", now, i+1)
		if wait < seconds*time.Second || wait > seconds*time.Second*105/100 {
			t.Fatal(i, wait)
		}
	}
	if Cooldown(503, "", now, 1) != 0 || Cooldown(200, "60", now, 1) != 0 || Cooldown(429, "99999999999999999999999", now, 1) < time.Hour {
		t.Fatal("invalid cooldown")
	}
}
