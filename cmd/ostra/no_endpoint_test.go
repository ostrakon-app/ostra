package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noEndpointEnv makes the environment hermetic: an empty HOME (no config file)
// and no endpoint from the environment, flags or BCTL_ fallback.
func noEndpointEnv(t *testing.T) {
	t.Helper()
	resetRootFlags(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("BCTL_ENDPOINT", "")
	t.Setenv("BCTL_API_KEY", "")
}

func TestRun_NoEndpointFailsWithHowToSetIt(t *testing.T) {
	noEndpointEnv(t)

	var code int
	out := captureStderr(t, func() { code = run([]string{"triggers", "list"}) })

	assert.Equal(t, 1, code)
	assert.Contains(t, out, "no_endpoint")
	for _, how := range []string{"--endpoint", "OSTRA_ENDPOINT", "ostra config set endpoint"} {
		assert.Contains(t, out, how)
	}
}

func TestNeedsEndpoint(t *testing.T) {
	tests := []struct {
		args      []string
		logoutAll bool
		want      bool
	}{
		{[]string{"triggers", "list"}, false, true},
		{[]string{"login"}, false, true},
		{[]string{"auth", "status"}, false, true},
		{[]string{"logout"}, true, true},
		{[]string{"logout"}, false, false},
		{[]string{"version"}, false, false},
		{[]string{"config", "list"}, false, false},
		{[]string{"config", "get", "endpoint"}, false, false},
		{[]string{"completion", "bash"}, false, false},
		{[]string{"help"}, false, false},
	}
	for _, tt := range tests {
		cmd, _, err := rootCmd.Find(tt.args)
		require.NoError(t, err, "%v", tt.args)
		logoutAll = tt.logoutAll
		assert.Equal(t, tt.want, needsEndpoint(cmd), "%v", tt.args)
	}
	logoutAll = false
}

func TestRun_NoEndpointKeepsLocalCommandsWorking(t *testing.T) {
	for _, args := range [][]string{
		{"version"},
		{"config", "list"},
		{"config", "set", "output", "json"},
		{"help"},
		{"logout"},
	} {
		noEndpointEnv(t)
		captureStdout(t, func() {
			assert.Zero(t, run(args), "%v", args)
		})
	}
}

func TestRun_NoEndpointHookStaysSilentAndExitsZero(t *testing.T) {
	noEndpointEnv(t)
	t.Setenv("OSTRA_API_KEY", "sk_test")

	code := run([]string{"events", "send", testTrigger, "--hook", "--sync"})

	assert.Zero(t, code)
}
