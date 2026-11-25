package main

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckCSVSupport(t *testing.T) {
	csvCommands := []struct {
		name string
		cmd  *cobra.Command
	}{
		{"triggers list", triggersListCmd},
		{"triggers metadata", triggersMetadataCmd},
		{"events list", eventsListCmd},
		{"events stats", eventsStatsCmd},
		{"groups list", groupsListCmd},
		{"groups triggers", groupsTriggersCmd},
		{"groups stats", groupsStatsCmd},
		{"api-keys list", apiKeysListCmd},
		{"config list", configListCmd},
		{"account usage", accountUsageCmd},
	}

	for _, tt := range csvCommands {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, checkCSVSupport(tt.cmd, "csv"))
			require.NoError(t, checkCSVSupport(tt.cmd, "table"))
			require.NoError(t, checkCSVSupport(tt.cmd, "json"))
		})
	}

	scalarCommands := []struct {
		name string
		cmd  *cobra.Command
	}{
		{"version", versionCmd},
		{"register", registerCmd},
		{"login", loginCmd},
		{"logout", logoutCmd},
		{"auth status", authStatusCmd},
		{"auth rotate", authRotateCmd},
		{"triggers get", triggersGetCmd},
		{"triggers create", triggersCreateCmd},
		{"triggers update", triggersUpdateCmd},
		{"triggers delete", triggersDeleteCmd},
		{"events send", eventsSendCmd},
		{"groups get", groupsGetCmd},
		{"groups create", groupsCreateCmd},
		{"groups update", groupsUpdateCmd},
		{"groups delete", groupsDeleteCmd},
		{"api-keys create", apiKeysCreateCmd},
		{"api-keys revoke", apiKeysRevokeCmd},
		{"account me", accountMeCmd},
		{"config get", configGetCmd},
		{"config set", configSetCmd},
		{"config unset", configUnsetCmd},
	}

	for _, tt := range scalarCommands {
		t.Run(tt.name, func(t *testing.T) {
			require.Error(t, checkCSVSupport(tt.cmd, "csv"))
			require.NoError(t, checkCSVSupport(tt.cmd, "table"))
			require.NoError(t, checkCSVSupport(tt.cmd, "json"))
		})
	}
}

func TestConfigList_CSV(t *testing.T) {
	resetRootFlags(t)

	// Hermetic HOME so config loading uses defaults instead of the
	// developer's real ~/.config/ostra.
	t.Setenv("HOME", t.TempDir())

	rootCmd.SetArgs([]string{"config", "list", "--output", "csv"})

	out := captureStdout(t, func() {
		require.NoError(t, rootCmd.Execute())
	})

	assert.Contains(t, out, "Key,Value\n")
	assert.Contains(t, out, "endpoint,https://ostrakon.dev/api/v1\n")
	assert.Contains(t, out, "output,\n")
}

func TestVersion_RejectsCSV(t *testing.T) {
	resetRootFlags(t)
	t.Setenv("HOME", t.TempDir())

	rootCmd.SetArgs([]string{"version", "--output", "csv"})
	err := rootCmd.Execute()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "csv output is not supported for this command")
}

// resetRootFlags clears the package-level flag vars so a test is not affected
// by flags parsed during a previous rootCmd.Execute() call in the same process.
func resetRootFlags(t *testing.T) {
	t.Helper()

	flagOutput = ""
	flagAPIKey = ""
	flagEndpoint = ""
	flagQuiet = false
	resetFlagSet(rootCmd)

	t.Setenv("OSTRA_ENDPOINT", "")
	t.Setenv("OSTRA_OUTPUT", "")
	t.Setenv("OSTRA_API_KEY", "")
}

// captureStdout runs fn while redirecting os.Stdout to a buffer, returning
// everything written to stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	old := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)

	os.Stdout = w
	defer func() { os.Stdout = old }()

	fn()

	require.NoError(t, w.Close())
	os.Stdout = old

	var buf bytes.Buffer
	_, err = io.Copy(&buf, r)
	require.NoError(t, err)
	require.NoError(t, r.Close())

	return buf.String()
}
