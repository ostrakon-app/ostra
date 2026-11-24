package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
)

func TestCheckJWTAuth(t *testing.T) {
	jwtClient := client.New("http://example.test/api/v1", client.NewAuthResolver("", "", &client.Tokens{AccessToken: "jwt-token"}))
	apiKeyClient := client.New("http://example.test/api/v1", client.NewAuthResolver("sk_test", "", nil))

	jwtOnly := []struct {
		name string
		cmd  *cobra.Command
	}{
		{"auth rotate", authRotateCmd},
		{"api-keys list", apiKeysListCmd},
		{"api-keys create", apiKeysCreateCmd},
		{"api-keys revoke", apiKeysRevokeCmd},
	}

	for _, tt := range jwtOnly {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, checkJWTAuth(tt.cmd, apiKeyClient), client.ErrJWTAuthRequired)
			require.NoError(t, checkJWTAuth(tt.cmd, jwtClient))
		})
	}

	t.Run("non-jwt command allows api key", func(t *testing.T) {
		require.NoError(t, checkJWTAuth(triggersListCmd, apiKeyClient))
	})
}

func TestJWTAuthGuard_BlocksCommand(t *testing.T) {
	// Hermetic HOME so config and token loading use a temp dir instead of the
	// developer's real ~/.config/ostra.
	t.Setenv("HOME", t.TempDir())

	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
	}))
	defer srv.Close()

	rootCmd.SetArgs([]string{"api-keys", "list", "--api-key", "sk_test", "--endpoint", srv.URL + "/api/v1"})
	err := rootCmd.Execute()

	// The guard is wired into rootCmd.PersistentPreRunE: the command fails
	// there and its RunE (which owns the HTTP call) never runs.
	var ee *exitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 3, ee.code)
	assert.Equal(t, "forbidden", ee.errCode)
	assert.Contains(t, ee.message, "requires JWT auth")
	assert.Equal(t, int32(0), atomic.LoadInt32(&requests))
}

func TestLogoutAll_RefusesAPIKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tokenPath := client.DefaultTokenPath()
	require.NoError(t, client.NewTokenStore(tokenPath).Save(&client.Tokens{AccessToken: "jwt-token", RefreshToken: "refresh"}))

	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
	}))
	defer srv.Close()

	t.Cleanup(func() { logoutAll = false })
	rootCmd.SetArgs([]string{"logout", "--all", "--api-key", "sk_test", "--endpoint", srv.URL + "/api/v1"})
	err := rootCmd.Execute()

	var ee *exitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, "forbidden", ee.errCode)
	assert.Contains(t, ee.message, "ostra login")
	assert.Equal(t, int32(0), atomic.LoadInt32(&requests))

	tokens, loadErr := client.NewTokenStore(tokenPath).Load()
	require.NoError(t, loadErr)
	assert.NotNil(t, tokens, "a refused logout --all must keep the local tokens")
}
