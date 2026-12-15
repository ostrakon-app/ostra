package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
)

func resetAuthFlags(t *testing.T) {
	t.Helper()
	resetSendState(t)
	resetFlagSet(loginCmd)
	loginSSO, loginProvider, loginDevice, loginNoBrowser = false, "", false, false
	oldOpen, oldSleep, oldWait := openBrowserFn, ssoPollSleep, ssoCallbackWait
	t.Cleanup(func() { openBrowserFn, ssoPollSleep, ssoCallbackWait = oldOpen, oldSleep, oldWait })
	resetFlagSet(registerCmd)
	resetFlagSet(authPasswordCmd)
	loginIdentifier = ""
	loginPasswordStdin = false
	registerUsername = ""
	registerEmail = ""
	registerPasswordStdin = false
	authPasswordStdin = false

	oldStdin, oldIsTTY, oldReadPass := stdin, isTerminalFn, readPasswordFn
	t.Cleanup(func() {
		stdin = oldStdin
		isTerminalFn = oldIsTTY
		readPasswordFn = oldReadPass
	})
}

func TestAuthFlags_NoPasswordOrOSPFlags(t *testing.T) {
	assert.Nil(t, loginCmd.Flags().Lookup("osp"))
	assert.Nil(t, loginCmd.Flags().Lookup("password"))
	assert.Nil(t, registerCmd.Flags().Lookup("password"))
	assert.Nil(t, authPasswordCmd.Flags().Lookup("password"))
	assert.Nil(t, authPasswordCmd.Flags().Lookup("new-password"))

	for _, sub := range authCmd.Commands() {
		assert.NotEqual(t, "rotate", sub.Name(), "auth rotate must be removed")
	}
}

func TestLogin_PasswordStdin(t *testing.T) {
	resetAuthFlags(t)

	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/auth/login", r.URL.Path)
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(b, &gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok_access","refresh_token":"tok_refresh","expires_in":900}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OSTRA_ENDPOINT", srv.URL)

	// Leading/trailing spaces in password must be preserved.
	stdin = strings.NewReader("  my secret pass  \n")
	rootCmd.SetArgs([]string{"login", "--identifier", "alice", "--password-stdin"})
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	require.NoError(t, err)
	assert.Contains(t, out, "Logged in successfully.")
	assert.Equal(t, map[string]string{
		"identifier": "alice",
		"password":   "  my secret pass  ",
	}, gotBody)

	tokens, err := client.NewTokenStore(client.DefaultTokenPath()).Load()
	require.NoError(t, err)
	require.NotNil(t, tokens)
	assert.Equal(t, "tok_access", tokens.AccessToken)
	assert.Equal(t, "tok_refresh", tokens.RefreshToken)
}

func TestLogin_InteractiveTTY(t *testing.T) {
	resetAuthFlags(t)

	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(b, &gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"jwt_1","refresh_token":"ref_1","expires_in":900}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OSTRA_ENDPOINT", srv.URL)

	stdin = strings.NewReader("alice@example.com\n")
	isTerminalFn = func(int) bool { return true }
	readPasswordFn = func(int) ([]byte, error) { return []byte("correct-horse-battery-staple"), nil }

	rootCmd.SetArgs([]string{"login"})
	var err error
	captureStderr(t, func() {
		captureStdout(t, func() { err = rootCmd.Execute() })
	})
	require.NoError(t, err)
	assert.Equal(t, "alice@example.com", gotBody["identifier"])
	assert.Equal(t, "correct-horse-battery-staple", gotBody["password"])
}

func TestLogin_Errors(t *testing.T) {
	t.Run("password-stdin requires identifier", func(t *testing.T) {
		resetAuthFlags(t)
		t.Setenv("OSTRA_ENDPOINT", "http://127.0.0.1:1")
		stdin = strings.NewReader("secret-password\n")
		rootCmd.SetArgs([]string{"login", "--password-stdin"})
		err := rootCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--identifier is required")
	})

	t.Run("non-tty without password-stdin fails", func(t *testing.T) {
		resetAuthFlags(t)
		t.Setenv("OSTRA_ENDPOINT", "http://127.0.0.1:1")
		stdin = strings.NewReader("secret-password\n")
		isTerminalFn = func(int) bool { return false }
		rootCmd.SetArgs([]string{"login", "--identifier", "alice"})
		err := rootCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--password-stdin")
	})
}

func TestRegister_PasswordStdinAutoLogin(t *testing.T) {
	resetAuthFlags(t)

	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/auth/register", r.URL.Path)
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(b, &gotBody))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"account_id":"550e8400-e29b-41d4-a716-446655440000","username":"alice","email":"alice@example.com","access_token":"reg_access","refresh_token":"reg_refresh","expires_in":900}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OSTRA_ENDPOINT", srv.URL)

	stdin = strings.NewReader("correct-horse-battery-staple\n")
	rootCmd.SetArgs([]string{"register", "--username", "alice", "--email", "alice@example.com", "--password-stdin", "-o", "table"})
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	require.NoError(t, err)
	assert.Contains(t, out, "Account ID: 550e8400-e29b-41d4-a716-446655440000")
	assert.Contains(t, out, "Username:   alice")
	assert.Contains(t, out, "Email:      alice@example.com")
	assert.Contains(t, out, "Logged in successfully.")
	assert.Equal(t, map[string]string{
		"username": "alice",
		"email":    "alice@example.com",
		"password": "correct-horse-battery-staple",
	}, gotBody)

	tokens, err := client.NewTokenStore(client.DefaultTokenPath()).Load()
	require.NoError(t, err)
	require.NotNil(t, tokens)
	assert.Equal(t, "reg_access", tokens.AccessToken)
	assert.Equal(t, "reg_refresh", tokens.RefreshToken)
}

func TestRegister_InteractiveMismatch(t *testing.T) {
	resetAuthFlags(t)
	t.Setenv("OSTRA_ENDPOINT", "http://127.0.0.1:1")

	stdin = strings.NewReader("alice\nalice@example.com\n")
	isTerminalFn = func(int) bool { return true }
	calls := 0
	readPasswordFn = func(int) ([]byte, error) {
		calls++
		if calls == 1 {
			return []byte("first-password-123"), nil
		}
		return []byte("second-password-456"), nil
	}

	rootCmd.SetArgs([]string{"register"})
	var err error
	captureStderr(t, func() { err = rootCmd.Execute() })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "passwords do not match")
}

func TestAuthPassword_PasswordStdin(t *testing.T) {
	resetAuthFlags(t)

	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/auth/password", r.URL.Path)
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(b, &gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OSTRA_ENDPOINT", srv.URL)
	require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt-token", ExpiresIn: 900}))

	stdin = strings.NewReader("old-password-123\nnew-password-456\n")
	rootCmd.SetArgs([]string{"auth", "password", "--password-stdin", "-o", "table"})
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	require.NoError(t, err)
	assert.Contains(t, out, "Password updated.")
	assert.Equal(t, map[string]string{
		"current_password": "old-password-123",
		"new_password":     "new-password-456",
	}, gotBody)
}

func TestAuthPassword_InteractiveMismatch(t *testing.T) {
	resetAuthFlags(t)
	t.Setenv("OSTRA_ENDPOINT", "http://127.0.0.1:1")
	require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt-token", ExpiresIn: 900}))

	isTerminalFn = func(int) bool { return true }
	passwords := []string{"old-password-123", "new-password-456", "wrong-confirm-789"}
	idx := 0
	readPasswordFn = func(int) ([]byte, error) {
		p := passwords[idx]
		idx++
		return []byte(p), nil
	}

	rootCmd.SetArgs([]string{"auth", "password"})
	var err error
	captureStderr(t, func() { err = rootCmd.Execute() })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "passwords do not match")
}

func TestAuthStatusAndAccountMe_ShowUsernameAndEmail(t *testing.T) {
	const reply = `{"id":"550e8400-e29b-41d4-a716-446655440000","username":"alice","email":"alice@example.com","has_password":true,"display_name":"Alice","plan":"free","limits":{"rpm":60,"max_triggers":5,"retention":"7d"},"created_at":"2026-01-15T10:30:00Z"}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)

	t.Run("auth status table", func(t *testing.T) {
		resetAuthFlags(t)
		t.Setenv("OSTRA_ENDPOINT", srv.URL)
		require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt", ExpiresIn: 900}))
		rootCmd.SetArgs([]string{"auth", "status", "-o", "table"})
		var err error
		out := captureStdout(t, func() { err = rootCmd.Execute() })
		require.NoError(t, err)
		assert.Contains(t, out, "Username: alice")
		assert.Contains(t, out, "Email:    alice@example.com")
	})

	t.Run("auth status json", func(t *testing.T) {
		resetAuthFlags(t)
		t.Setenv("OSTRA_ENDPOINT", srv.URL)
		require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt", ExpiresIn: 900}))
		rootCmd.SetArgs([]string{"auth", "status", "-o", "json"})
		var err error
		out := captureStdout(t, func() { err = rootCmd.Execute() })
		require.NoError(t, err)
		var env struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(out), &env))
		assert.Equal(t, "alice", env.Data["username"])
		assert.Equal(t, "alice@example.com", env.Data["email"])
	})

	t.Run("account me table", func(t *testing.T) {
		resetAuthFlags(t)
		t.Setenv("OSTRA_ENDPOINT", srv.URL)
		require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt", ExpiresIn: 900}))
		rootCmd.SetArgs([]string{"account", "me", "-o", "table"})
		var err error
		out := captureStdout(t, func() { err = rootCmd.Execute() })
		require.NoError(t, err)
		assert.Contains(t, out, "Username:     alice")
		assert.Contains(t, out, "Email:        alice@example.com")
		assert.Contains(t, out, "Name:         Alice")
	})
}
