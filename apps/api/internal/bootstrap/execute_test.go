package bootstrap

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExecuteReportsInvalidEnvironmentWithoutValues(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("config", 0o700))
	const base = "version: 1\nserver: {host: auto}\nmail: {transport: auto}\nlogging: {console_format: auto, file: {mode: auto}}\n"
	require.NoError(t, os.WriteFile("config/default.yaml", []byte(base), 0o600))
	const marker = "private-fixture"
	t.Setenv("API_DATABASE_URL", "postgres://user:"+marker+"%zz@localhost/db")
	t.Setenv("API_WEB_TOKEN", marker)
	var stderr bytes.Buffer
	require.Equal(t, 1, Execute(nil, io.Discard, &stderr))
	require.Contains(t, stderr.String(), "configuration_failed")
	require.Contains(t, stderr.String(), "API_DATABASE_URL")
	require.Contains(t, stderr.String(), "API_WEB_TOKEN")
	require.NotContains(t, stderr.String(), marker)
}

func TestParseInvocationAcceptsOnlyServiceOrHealthcheck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		args            []string
		wantHealthcheck bool
		wantError       bool
	}{
		{name: "service"},
		{name: "healthcheck", args: []string{"--healthcheck"}, wantHealthcheck: true},
		{name: "old mode flag", args: []string{"--mode", "production"}, wantError: true},
		{name: "old config flag", args: []string{"--config", "config/conf.yaml"}, wantError: true},
		{name: "subcommand", args: []string{"healthcheck"}, wantError: true},
		{name: "duplicate", args: []string{"--healthcheck", "--healthcheck"}, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseInvocation(test.args)
			if (err != nil) != test.wantError {
				t.Fatalf("parseInvocation() error = %v, wantError %t", err, test.wantError)
			}
			if got != test.wantHealthcheck {
				t.Fatalf("healthcheck = %t, want %t", got, test.wantHealthcheck)
			}
		})
	}
}
