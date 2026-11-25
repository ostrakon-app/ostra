package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
)

// legacyEnvSend points ostra at a test API through BCTL_* only and returns the
// buffer that receives the deprecation notices.
func legacyEnvSend(t *testing.T) *bytes.Buffer {
	t.Helper()
	_, _ = newSendEnv(t, 201, 0)
	endpoint := os.Getenv("OSTRA_ENDPOINT")
	t.Setenv("OSTRA_ENDPOINT", "")
	t.Setenv("OSTRA_API_KEY", "")
	t.Setenv("BCTL_ENDPOINT", endpoint)
	t.Setenv("BCTL_API_KEY", "sk_test")

	var buf bytes.Buffer
	prev := config.SetWarnOutput(&buf)
	t.Cleanup(func() { config.SetWarnOutput(prev) })
	return &buf
}

func TestRun_HookStaysSilentWithLegacyEnv(t *testing.T) {
	buf := legacyEnvSend(t)
	code := run([]string{"events", "send", testTrigger, "--hook", "--sync"})
	require.Zero(t, code)
	assert.Empty(t, buf.String(), "hook mode must not print the deprecation notice")
}

func TestRun_HookStrictKeepsTheDeprecationNotice(t *testing.T) {
	buf := legacyEnvSend(t)
	code := run([]string{"events", "send", testTrigger, "--hook", "--strict"})
	require.Zero(t, code)
	assert.Contains(t, buf.String(), "BCTL_API_KEY is deprecated")
}

func TestRun_RestoresWarnOutputAfterHook(t *testing.T) {
	buf := legacyEnvSend(t)
	run([]string{"events", "send", testTrigger, "--hook", "--sync"})
	t.Setenv("BCTL_OUTPUT", "json")
	_ = config.Getenv("OUTPUT")
	assert.Contains(t, buf.String(), "BCTL_OUTPUT is deprecated")
}

func TestQuietHook(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"events", "send", "t", "--hook"}, true},
		{[]string{"events", "send", "t", "--hook", "--sync"}, true},
		{[]string{"events", "send", "t", "--hook", "--strict"}, false},
		{[]string{"events", "send", "t"}, false},
		{[]string{"triggers", "list"}, false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, quietHook(tt.args), "%v", tt.args)
	}
}

func TestWarnLegacyName_SkippedInQuietHook(t *testing.T) {
	// main() only calls warnLegacyName when quietHook is false; the notice itself
	// is unchanged for a bctl invocation.
	var buf bytes.Buffer
	warnLegacyName("/usr/bin/bctl", &buf)
	assert.Contains(t, buf.String(), "bctl is deprecated")
	assert.True(t, quietHook([]string{"events", "send", "t", "--hook"}))
}
