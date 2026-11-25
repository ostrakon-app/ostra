package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
)

// BEC-303: `account set-name` sends the display name, `--clear` sends an empty
// string, it is JWT-only, and `account me` shows the name when there is one.
func TestAccountSetName(t *testing.T) {
	const accountJSON = `{"id":"550e8400-e29b-41d4-a716-446655440000","plan":"free","limits":{"rpm":600,"retention":"7 days","max_triggers":5,"is_unlimited":false},"created_at":"2024-01-15T10:30:00Z"`

	type result struct {
		out      string
		err      error
		method   string
		path     string
		bodies   []string
		requests int
	}

	run := func(t *testing.T, reply string, apiKey bool, args ...string) result {
		t.Helper()
		resetSendState(t)
		resetFlagSet(accountSetNameCmd)
		accountSetNameClear = false

		var mu sync.Mutex
		var res result
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			// A JWT the client cannot parse is refreshed first: only count the account call.
			if r.URL.Path == "/auth/me" {
				res.requests++
				res.method, res.path = r.Method, r.URL.Path
				res.bodies = append(res.bodies, string(b))
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(reply))
		}))
		t.Cleanup(srv.Close)
		t.Setenv("OSTRA_ENDPOINT", srv.URL)
		if apiKey {
			t.Setenv("OSTRA_API_KEY", "sk_test")
		} else {
			require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt-token", RefreshToken: "refresh"}))
		}

		rootCmd.SetArgs(append([]string{"account"}, args...))
		res.out = captureStdout(t, func() { res.err = rootCmd.Execute() })
		return res
	}

	t.Run("sets the name", func(t *testing.T) {
		res := run(t, accountJSON+`,"display_name":"Alice"}`, false, "-o", "table", "set-name", "Alice")
		require.NoError(t, res.err)
		assert.Equal(t, http.MethodPatch, res.method)
		assert.Equal(t, "/auth/me", res.path)
		require.Len(t, res.bodies, 1)
		assert.JSONEq(t, `{"display_name":"Alice"}`, res.bodies[0])
		assert.Contains(t, res.out, "Display name set to Alice")
	})

	t.Run("clear sends an empty string", func(t *testing.T) {
		res := run(t, accountJSON+`}`, false, "-o", "table", "set-name", "--clear")
		require.NoError(t, res.err)
		require.Len(t, res.bodies, 1)
		assert.JSONEq(t, `{"display_name":""}`, res.bodies[0])
		assert.Contains(t, res.out, "Display name cleared")
	})

	t.Run("a name and --clear together, or neither, fail before any request", func(t *testing.T) {
		for _, args := range [][]string{{"set-name", "Alice", "--clear"}, {"set-name"}, {"set-name", "a", "b"}} {
			res := run(t, accountJSON+`}`, false, args...)
			require.Error(t, res.err, "%v", args)
			assert.Zero(t, res.requests, "%v", args)
		}
	})

	t.Run("an API key is refused locally, exit code forbidden", func(t *testing.T) {
		res := run(t, accountJSON+`}`, true, "set-name", "Alice")
		var ee *exitError
		require.ErrorAs(t, res.err, &ee)
		assert.Equal(t, "forbidden", ee.errCode)
		assert.Zero(t, res.requests)
	})

	t.Run("a server validation error maps to an exit code", func(t *testing.T) {
		resetSendState(t)
		resetFlagSet(accountSetNameCmd)
		accountSetNameClear = false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_display_name","message":"display_name must be 1 to 20 characters"}`))
		}))
		t.Cleanup(srv.Close)
		t.Setenv("OSTRA_ENDPOINT", srv.URL)
		require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt-token", RefreshToken: "refresh"}))

		rootCmd.SetArgs([]string{"account", "set-name", "bad@name"})
		var err error
		captureStdout(t, func() { err = rootCmd.Execute() })
		var ee *exitError
		require.ErrorAs(t, err, &ee)
		assert.Equal(t, "invalid_display_name", ee.errCode)
		assert.Equal(t, client.MapExitCode(http.StatusBadRequest), ee.code)
	})

	t.Run("me shows the name only when set", func(t *testing.T) {
		res := run(t, accountJSON+`,"display_name":"Alice"}`, true, "-o", "table", "me")
		require.NoError(t, res.err)
		assert.Contains(t, res.out, "Name:         Alice")

		res = run(t, accountJSON+`}`, true, "-o", "table", "me")
		require.NoError(t, res.err)
		assert.NotContains(t, res.out, "Name:")
	})
}
