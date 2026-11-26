package client_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
)

func TestClient_AutoRefresh_ExpiredToken(t *testing.T) {
	var refreshCalled int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/auth/refresh":
			atomic.AddInt32(&refreshCalled, 1)
			assert.Empty(t, r.Header.Get("Authorization"), "refresh request must be unauthenticated")
			var body struct {
				RefreshToken string `json:"refresh_token"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "refresh-123", body.RefreshToken)
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token":  "new-access",
				"refresh_token": "new-refresh",
				"expires_in":    int64(900),
			})
		case r.Method == "GET" && r.URL.Path == "/api/v1/triggers":
			assert.Equal(t, "Bearer new-access", r.Header.Get("Authorization"))
			w.WriteHeader(200)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	store := client.NewTokenStore(filepath.Join(dir, "auth.json"))
	tokens := &client.Tokens{
		AccessToken:  "old-access",
		RefreshToken: "refresh-123",
		ExpiresIn:    900,
		SavedAt:      time.Now().Add(-2 * time.Hour),
	}
	resolver := client.NewAuthResolver("", "", tokens)
	c := client.New(srv.URL+"/api/v1", resolver).WithTokenStore(store)

	resp, err := c.Get("/triggers", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, int32(1), atomic.LoadInt32(&refreshCalled))

	saved, err := store.Load()
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.Equal(t, "new-access", saved.AccessToken)
	assert.Equal(t, "new-refresh", saved.RefreshToken)
}

func TestClient_AutoRefresh_ValidTokenSkipsRefresh(t *testing.T) {
	var refreshCalled int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/v1/auth/refresh" {
			atomic.AddInt32(&refreshCalled, 1)
			t.Error("refresh endpoint should not be called for a valid token")
			w.WriteHeader(500)
			return
		}
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "/api/v1/triggers", r.URL.Path)
		assert.Equal(t, "Bearer valid-access", r.Header.Get("Authorization"))
		w.WriteHeader(200)
	}))
	defer srv.Close()

	store := client.NewTokenStore(filepath.Join(t.TempDir(), "auth.json"))
	tokens := &client.Tokens{
		AccessToken:  "valid-access",
		RefreshToken: "refresh-123",
		ExpiresIn:    900,
		SavedAt:      time.Now(),
	}
	resolver := client.NewAuthResolver("", "", tokens)
	c := client.New(srv.URL+"/api/v1", resolver).WithTokenStore(store)

	resp, err := c.Get("/triggers", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, int32(0), atomic.LoadInt32(&refreshCalled))
}

func TestClient_AutoRefresh_RefreshFailureSendsOriginalRequest(t *testing.T) {
	var refreshCalled int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/auth/refresh":
			atomic.AddInt32(&refreshCalled, 1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{
				"error":   "invalid_token",
				"message": "invalid or expired refresh token",
			})
		case r.Method == "GET" && r.URL.Path == "/api/v1/triggers":
			assert.Equal(t, "Bearer old-access", r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{
				"error":   "unauthorized",
				"message": "invalid token",
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	store := client.NewTokenStore(filepath.Join(t.TempDir(), "auth.json"))
	tokens := &client.Tokens{
		AccessToken:  "old-access",
		RefreshToken: "refresh-123",
		ExpiresIn:    900,
		SavedAt:      time.Now().Add(-2 * time.Hour),
	}
	resolver := client.NewAuthResolver("", "", tokens)
	c := client.New(srv.URL+"/api/v1", resolver).WithTokenStore(store)

	resp, err := c.Get("/triggers", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
	assert.Equal(t, int32(1), atomic.LoadInt32(&refreshCalled))
}

func TestClient_AutoRefresh_SaveFailureReturnsError(t *testing.T) {
	var refreshCalled int32
	var triggersCalled int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/auth/refresh":
			atomic.AddInt32(&refreshCalled, 1)
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token":  "new-access",
				"refresh_token": "new-refresh",
				"expires_in":    int64(900),
			})
		case r.Method == "GET" && r.URL.Path == "/api/v1/triggers":
			atomic.AddInt32(&triggersCalled, 1)
			w.WriteHeader(200)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	// A file where the token store's parent directory should be, so Save fails.
	dir := t.TempDir()
	blocking := filepath.Join(dir, "notadir")
	require.NoError(t, os.WriteFile(blocking, []byte("x"), 0600))
	store := client.NewTokenStore(filepath.Join(blocking, "auth.json"))

	tokens := &client.Tokens{
		AccessToken:  "old-access",
		RefreshToken: "refresh-123",
		ExpiresIn:    900,
		SavedAt:      time.Now().Add(-2 * time.Hour),
	}
	resolver := client.NewAuthResolver("", "", tokens)
	c := client.New(srv.URL+"/api/v1", resolver).WithTokenStore(store)

	resp, err := c.Get("/triggers", nil, nil)
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, int32(1), atomic.LoadInt32(&refreshCalled))
	assert.Equal(t, int32(0), atomic.LoadInt32(&triggersCalled))

	// Tokens are swapped in memory first, so the process is not left with a
	// stale refresh token that the server already rotated away.
	method, value := resolver.Resolve()
	assert.Equal(t, "jwt", method)
	assert.Equal(t, "new-access", value)
}

func TestClient_AutoRefresh_TimeoutIsErrTimeoutAndSkipsOriginal(t *testing.T) {
	var originalCalled int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/refresh" {
			time.Sleep(300 * time.Millisecond)
			return
		}
		atomic.AddInt32(&originalCalled, 1)
	}))
	defer srv.Close()

	store := client.NewTokenStore(filepath.Join(t.TempDir(), "auth.json"))
	tokens := &client.Tokens{AccessToken: "old", RefreshToken: "r", ExpiresIn: 900, SavedAt: time.Now().Add(-time.Hour)}
	c := client.New(srv.URL+"/api/v1", client.NewAuthResolver("", "", tokens)).
		WithTokenStore(store).WithTimeouts(50*time.Millisecond, time.Second)

	_, err := c.Get("/triggers", nil, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, client.ErrTimeout)
	assert.Zero(t, atomic.LoadInt32(&originalCalled))
}

func TestClient_Stream_RefreshSaveFailureIsLocalError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/refresh" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "new-access", "refresh_token": "new-refresh", "expires_in": int64(900),
		})
	}))
	defer srv.Close()

	// A regular file where the auth directory should be: the save cannot succeed.
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	authPath := filepath.Join(blocker, "auth.json")
	tokens := &client.Tokens{
		AccessToken: "old", RefreshToken: "refresh-123", ExpiresIn: 900,
		SavedAt: time.Now().Add(-2 * time.Hour),
	}
	c := client.New(srv.URL+"/api/v1", client.NewAuthResolver("", "", tokens)).
		WithTokenStore(client.NewTokenStore(authPath))

	_, err := c.Stream(context.Background(), "/events/stream", nil, "")

	var le *client.LocalError
	require.ErrorAs(t, err, &le)
	assert.Equal(t, authPath, le.Path)
	assert.Contains(t, err.Error(), authPath)
}

// The context of a generated-client request bounds the token refresh too: a
// slow /auth/refresh must not outlive it.
func TestClient_AutoRefresh_BoundedByRequestContext(t *testing.T) {
	release := make(chan struct{})
	var originalCalled int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/refresh" {
			<-release
			return
		}
		atomic.AddInt32(&originalCalled, 1)
	}))
	defer srv.Close()
	defer close(release)

	store := client.NewTokenStore(filepath.Join(t.TempDir(), "auth.json"))
	tokens := &client.Tokens{AccessToken: "old", RefreshToken: "r", ExpiresIn: 900, SavedAt: time.Now().Add(-time.Hour)}
	c := client.New(srv.URL+"/api/v1", client.NewAuthResolver("", "", tokens)).
		WithTokenStore(store).WithTimeouts(5*time.Second, 5*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/triggers", nil)
	require.NoError(t, err)

	start := time.Now()
	_, err = c.Do(req)
	require.Error(t, err)
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.Zero(t, atomic.LoadInt32(&originalCalled))
}
