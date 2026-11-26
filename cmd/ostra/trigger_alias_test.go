package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/config"
)

// BEC-307: every subcommand that takes a trigger accepts a UUID or an alias,
// like `events send` and `events stream`.
func TestTriggerArgAcceptsAlias(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		method string
		suffix string
	}{
		{"events list", []string{"events", "list"}, "GET", "/events"},
		{"events stats", []string{"events", "stats"}, "GET", "/stats"},
		{"triggers get", []string{"triggers", "get"}, "GET", ""},
		{"triggers metadata", []string{"triggers", "metadata"}, "GET", "/metadata"},
		{"triggers update", []string{"triggers", "update", "--name", "x"}, "PATCH", ""},
		{"triggers delete", []string{"triggers", "delete", "--force"}, "DELETE", ""},
	}
	for _, tt := range tests {
		run := func(t *testing.T, arg string) ([]recordedRequest, error) {
			t.Helper()
			resetSendState(t)
			resetCommandTree(eventsCmd)
			resetCommandTree(triggersCmd)
			saveConfig(t, func(c *config.Config) { require.NoError(t, c.Set("alias.pc-hit", otherUUID)) })
			// The trigger argument sits right after the subcommand name.
			args := append([]string{}, tt.args[:2]...)
			args = append(args, arg)
			args = append(args, tt.args[2:]...)
			args = append(args, "-o", "json")
			reqs, _, err := execAgainstStub(t, authAPIKey, replyWith(200, `{}`), args...)
			return reqs, err
		}

		t.Run(tt.name+": alias resolves", func(t *testing.T) {
			reqs, err := run(t, "pc-hit")
			require.NoError(t, err)
			require.Len(t, reqs, 1)
			assert.Equal(t, tt.method, reqs[0].Method)
			assert.Equal(t, "/triggers/"+otherUUID+tt.suffix, reqs[0].Path)
		})
		t.Run(tt.name+": uuid passes through", func(t *testing.T) {
			reqs, err := run(t, testTrigger)
			require.NoError(t, err)
			require.Len(t, reqs, 1)
			assert.Equal(t, "/triggers/"+testTrigger+tt.suffix, reqs[0].Path)
		})
		t.Run(tt.name+": unknown alias fails before the network", func(t *testing.T) {
			reqs, err := run(t, "nope")
			require.Error(t, err)
			assert.Contains(t, err.Error(), `unknown trigger alias "nope"`)
			assert.Empty(t, reqs)
		})
	}
}
