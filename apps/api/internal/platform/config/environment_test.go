package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadReportsAllEnvironmentProblemsWithoutValues(t *testing.T) {
	t.Parallel()

	const marker = "private-fixture"
	values := map[string]string{
		"API_PUBLIC_ORIGIN": "https://" + marker + "@example.com", "API_DATABASE_URL": marker, "API_WEB_TOKEN": marker, "API_AUTH_ACCESS_SECRET": marker,
		"API_TASK_WORKER_TOKEN": marker, "API_REQUEST_SIGNING_MASTER_KEY": marker,
		"API_GITHUB_CLIENT_SECRET": marker,
		"API_BLOGSCLUB_CLIENT_ID":  marker, "API_BACKUP_COS_SECRET_KEY": marker,
		"AWS_SESSION_TOKEN": marker,
	}
	paths := writeConfigPair(t, testDefaultYAML, "mode: production\nauth:\n  web_base_url: https://example.test\n")
	_, err := load(paths, func(key string) string { return values[key] })
	require.Error(t, err)
	diagnostic := err.Error()
	require.NotContains(t, diagnostic, marker)
	var keys []string
	for issue := range strings.SplitSeq(diagnostic, "; ") {
		key, _, _ := strings.Cut(issue, " ")
		keys = append(keys, key)
	}
	require.ElementsMatch(t, []string{
		"API_PUBLIC_ORIGIN", "API_MIGRATION_DATABASE_URL", "API_DATABASE_URL", "API_REDIS_URL", "API_HEALTHCHECK_TOKEN",
		"API_WEB_TOKEN", "API_AUTH_WEB_TOKEN", "API_AUTH_ACCESS_SECRET", "API_AUTH_REFRESH_SECRET", "API_TASK_WORKER_TOKEN",
		"API_REQUEST_SIGNING_MASTER_KEY", "API_GITHUB_CLIENT_ID", "API_BLOGSCLUB_CLIENT_SECRET",
		"API_BACKUP_COS_SECRET_ID", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
	}, keys)
	require.True(t, slices.IsSorted(keys), "diagnostics should be ordered by variable name")
}

func TestProductionRequiresExplicitMasterKey(t *testing.T) {
	paths := writeConfigPair(t, testDefaultYAML, "mode: production\nauth:\n  web_base_url: https://example.test\n")
	_, err := load(paths, func(key string) string {
		if key == "API_REQUEST_SIGNING_MASTER_KEY" {
			return ""
		}
		return serviceEnvironment(key)
	})
	require.ErrorContains(t, err, "API_REQUEST_SIGNING_MASTER_KEY is required")
}

func TestDevelopmentLoadsWithoutOptionalCredentials(t *testing.T) {
	t.Parallel()
	getenv := func(key string) string {
		switch key {
		case "API_MAIL_SMTP_URL", "API_DATABASE_URL", "API_MIGRATION_DATABASE_URL",
			"API_REDIS_URL", "API_HEALTHCHECK_TOKEN", "API_WEB_TOKEN", "API_AUTH_WEB_TOKEN":
			return serviceEnvironment(key)
		case "AWS_SESSION_TOKEN":
			return "unused-by-smtp"
		}
		return ""
	}
	result, err := load(writeConfigPair(t, testDefaultYAML, testDevelopmentOverrideYAML), getenv)
	require.NoError(t, err)
	require.NotEmpty(t, result.Auth.AccessSecret)
	require.NotEmpty(t, result.Auth.RefreshSecret)
	require.Empty(t, result.Edge.WorkerToken)
	require.Equal(t, "https://api.heyblog.net", result.Edge.PublicOrigin)
}

func TestLoadRequiresBothCOSCredentialsWhenEnabled(t *testing.T) {
	t.Parallel()
	paths := writeConfigPair(t, testDefaultYAML, "mode: development\nbackup_cos:\n  enabled: true\n  bucket: backup-123\n  region: ap-singapore\n")
	_, err := load(paths, serviceEnvironment)
	require.ErrorContains(t, err, "API_BACKUP_COS_SECRET_ID")
	require.ErrorContains(t, err, "API_BACKUP_COS_SECRET_KEY")
}

func TestSeparateWebCredentials(t *testing.T) {
	t.Parallel()
	for _, token := range []string{"", "short", testWebToken} {
		_, err := load(writeConfigPair(t, testDefaultYAML, testDevelopmentOverrideYAML), func(key string) string {
			if key == "API_AUTH_WEB_TOKEN" {
				return token
			}
			return serviceEnvironment(key)
		})
		require.ErrorContains(t, err, "API_AUTH_WEB_TOKEN")
	}
}
