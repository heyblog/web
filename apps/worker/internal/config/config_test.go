package config

import (
	"errors"
	"strings"
	"testing"
)

func TestParseReportsAllInvalidSettingsWithoutValues(t *testing.T) {
	env := map[string]string{
		"TASK_WORKER_API_URL": "https://private-value@example.test",
	}
	_, err := Parse(func(key string) string { return env[key] })
	if !errors.Is(err, ErrConfiguration) {
		t.Fatalf("expected configuration error, got %v", err)
	}
	fields := []string{"TASK_WORKER_API_URL", "API_TASK_WORKER_TOKEN"}
	remainder := err.Error()
	for _, field := range fields {
		_, rest, found := strings.Cut(remainder, field)
		if !found {
			t.Fatalf("missing or out-of-order field %s in %v", field, err)
		}
		remainder = rest
	}
	if strings.Contains(err.Error(), "private-value") {
		t.Fatal("diagnostic included a supplied value")
	}
}

func TestParseAcceptsAPIOriginWithoutEdgeProviders(t *testing.T) {
	env := map[string]string{"TASK_WORKER_API_URL": "http://localhost:10206/", "API_TASK_WORKER_TOKEN": strings.Repeat("a", 32), "HEYBLOG_BUILD_COMMIT": "622bc62df9e3b1e7d10205d8b52550e67f56933b"}
	settings, err := Parse(func(key string) string { return env[key] })
	if err != nil || settings.APIURL != "http://localhost:10206" || settings.Version != env["HEYBLOG_BUILD_COMMIT"] {
		t.Fatalf("unexpected origin %q, error %v", settings.APIURL, err)
	}
}

func TestParseUsesSafeUnknownBuildFallback(t *testing.T) {
	env := map[string]string{"TASK_WORKER_API_URL": "http://localhost:10206", "API_TASK_WORKER_TOKEN": strings.Repeat("a", 32)}
	settings, err := Parse(func(key string) string { return env[key] })
	if err != nil || settings.Version != "unknown" || settings.Health != "127.0.0.1:10301" {
		t.Fatalf("version=%q error=%v", settings.Version, err)
	}
}
