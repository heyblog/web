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
