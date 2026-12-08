package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuildConfigAcceptsContainerMetadata(t *testing.T) {
	t.Parallel()
	values := map[string]string{
		"HEYBLOG_BUILD_COMMIT": "622bc62df9e3b1e7d10205d8b52550e67f56933b",
		"HEYBLOG_BUILD_TIME":   "2026-12-07T12:34:56Z",
	}
	env := environment{getenv: func(key string) string { return values[key] }}

	build := env.buildConfig()

	require.NoError(t, env.err())
	require.Equal(t, values["HEYBLOG_BUILD_COMMIT"], build.Commit)
	require.NotNil(t, build.BuiltAt)
	require.Equal(t, time.Date(2026, 12, 7, 12, 34, 56, 0, time.UTC), *build.BuiltAt)
}

func TestBuildConfigUsesSafeLocalFallbackAndRejectsInvalidValues(t *testing.T) {
	t.Parallel()
	empty := environment{getenv: func(string) string { return "" }}
	require.Equal(t, BuildConfig{Commit: "unknown"}, empty.buildConfig())
	require.NoError(t, empty.err())

	invalid := environment{getenv: func(key string) string {
		return map[string]string{
			"HEYBLOG_BUILD_COMMIT": "invalid commit",
			"HEYBLOG_BUILD_TIME":   "yesterday",
		}[key]
	}}
	_ = invalid.buildConfig()
	require.Error(t, invalid.err())
}
