package config

import (
	"strings"
	"time"
)

type BuildConfig struct {
	Commit  string
	BuiltAt *time.Time
}

func (env *environment) buildConfig() BuildConfig {
	commit := strings.TrimSpace(env.getenv("HEYBLOG_BUILD_COMMIT"))
	if commit == "" {
		commit = "unknown"
	}
	if len(commit) > 120 || strings.ContainsAny(commit, " \t\r\n") {
		env.issue("HEYBLOG_BUILD_COMMIT", "must be at most 120 bytes without whitespace")
	}

	rawBuiltAt := strings.TrimSpace(env.getenv("HEYBLOG_BUILD_TIME"))
	if rawBuiltAt == "" {
		return BuildConfig{Commit: commit}
	}
	builtAt, err := time.Parse(time.RFC3339, rawBuiltAt)
	if err != nil {
		env.issue("HEYBLOG_BUILD_TIME", "must be an RFC3339 timestamp")
		return BuildConfig{Commit: commit}
	}
	builtAt = builtAt.UTC()
	return BuildConfig{Commit: commit, BuiltAt: &builtAt}
}
