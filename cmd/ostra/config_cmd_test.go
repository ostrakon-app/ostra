package main

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
)

// fileConfig is a config file where every key differs from the defaults, so a
// leaked override or a reset to default shows up.
func fileConfig(c *config.Config) {
	c.Endpoint = "https://file.example/api/v1"
	c.Output = "table"
	c.Timeout = 7 * time.Second
	c.ConnectTimeout = 3 * time.Second
	c.APIKeyFile = "/file/key"
	c.AliasesFile = "/file/aliases"
	c.FailLog = "/file/fail.log"
	c.FailLogMaxLines = 11
	c.MaxBodyBytes = 22
	c.FileAPIKey = "sk_hand_written"
	c.Aliases = map[string]string{"old": otherUUID}
}

// overrideEnv sets every env override, some of them invalid for the effective
// config (bad key file, csv output) to prove set/unset ignore them.
var overrideEnv = map[string]string{
	"OSTRA_ENDPOINT":        "https://env.example/api/v1",
	"OSTRA_OUTPUT":          "csv",
	"OSTRA_TIMEOUT":         "1s",
	"OSTRA_CONNECT_TIMEOUT": "2s",
	"OSTRA_API_KEY":         "sk_env_secret",
	"OSTRA_API_KEY_FILE":    "/nonexistent/key",
}

var overrideFlags = []string{
	"--endpoint", "https://flag.example/api/v1",
	"--output", "json",
	"--timeout", "4s",
	"--connect-timeout", "6s",
	"--api-key", "sk_flag_secret",
	"--api-key-file", "/nonexistent/flag-key",
}

var overrideValues = []string{
	"env.example", "flag.example", "sk_env_secret", "sk_flag_secret",
	"/nonexistent", "csv", "json", "1s", "2s", "4s", "6s",
}

func TestConfigWrite_KeepsOverridesOutOfFile(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want func(*config.Config)
	}{
		{"set alias", []string{"config", "set", "alias.x", testTrigger},
			func(c *config.Config) { c.Aliases["x"] = testTrigger }},
		{"set output", []string{"config", "set", "output", "plain"},
			func(c *config.Config) { c.Output = "plain" }},
		{"unset alias", []string{"config", "unset", "alias.old"},
			func(c *config.Config) { c.Aliases = nil }},
		{"unset timeout", []string{"config", "unset", "timeout"},
			func(c *config.Config) { c.Timeout = config.DefaultTimeout }},
	}
	sources := []struct {
		name  string
		env   map[string]string
		flags []string
	}{
		{"env", overrideEnv, nil},
		{"flags", nil, overrideFlags},
		{"env and flags", overrideEnv, overrideFlags},
	}

	for _, tt := range tests {
		for _, src := range sources {
			t.Run(tt.name+"/"+src.name, func(t *testing.T) {
				resetSendState(t)
				saveConfig(t, fileConfig)
				for k, v := range src.env {
					t.Setenv(k, v)
				}

				rootCmd.SetArgs(append(append([]string{}, tt.args...), src.flags...))
				require.NoError(t, rootCmd.Execute())

				want := config.New()
				fileConfig(want)
				tt.want(want)
				got, err := config.Load()
				require.NoError(t, err)
				assert.Equal(t, want, got)

				raw, err := os.ReadFile(config.DefaultPath())
				require.NoError(t, err)
				for _, v := range overrideValues {
					assert.NotContains(t, string(raw), v)
				}
				assert.Contains(t, string(raw), "api_key: sk_hand_written")

				info, err := os.Stat(config.DefaultPath())
				require.NoError(t, err)
				assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
			})
		}
	}
}

func TestConfigSet_MissingFileWritesNoOverrides(t *testing.T) {
	resetSendState(t)
	for k, v := range overrideEnv {
		t.Setenv(k, v)
	}

	rootCmd.SetArgs(append([]string{"config", "set", "alias.x", testTrigger}, overrideFlags...))
	require.NoError(t, rootCmd.Execute())

	// Missing file: Load returns defaults, so the new file holds the defaults
	// plus the change, never env or flag values.
	want := config.New()
	want.Aliases = map[string]string{"x": testTrigger}
	got, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestConfigList_ShowsEffectiveValues(t *testing.T) {
	resetSendState(t)
	saveConfig(t, fileConfig)
	t.Setenv("OSTRA_TIMEOUT", "1s")

	rootCmd.SetArgs([]string{"config", "list", "--output", "csv"})
	out := captureStdout(t, func() { require.NoError(t, rootCmd.Execute()) })

	assert.Contains(t, out, "timeout,1s\n")
	assert.Contains(t, out, "endpoint,https://file.example/api/v1\n")
}
