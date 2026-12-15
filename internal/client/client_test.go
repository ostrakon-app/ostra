package client_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
)

func TestClient_Get(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "/api/v1/triggers", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]string{{"name": "test"}})
	}))
	defer srv.Close()

	c := client.New(srv.URL+"/api/v1", nil)
	var result []map[string]string
	resp, err := c.Get("/triggers", nil, &result)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "test", result[0]["name"])
}

func TestClient_Post(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		assert.Equal(t, "my-trigger", body["name"])
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]string{"id": "abc"})
	}))
	defer srv.Close()

	c := client.New(srv.URL+"/api/v1", nil)
	body := map[string]string{"name": "my-trigger"}
	var result map[string]string
	resp, err := c.Post("/triggers", body, &result)
	require.NoError(t, err)
	assert.Equal(t, 201, resp.StatusCode)
	assert.Equal(t, "abc", result["id"])
}

func TestClient_AuthHeaders_JWT(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer jwt-token", r.Header.Get("Authorization"))
		w.WriteHeader(200)
	}))
	defer srv.Close()

	tokens := &client.Tokens{AccessToken: "jwt-token"}
	resolver := client.NewAuthResolver("", "", tokens)
	c := client.New(srv.URL+"/api/v1", resolver)
	_, err := c.Get("/test", nil, nil)
	require.NoError(t, err)
}

func TestClient_AuthHeaders_APIKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "my-api-key", r.Header.Get("X-API-Key"))
		w.WriteHeader(200)
	}))
	defer srv.Close()

	resolver := client.NewAuthResolver("my-api-key", "", nil)
	c := client.New(srv.URL+"/api/v1", resolver)
	_, err := c.Get("/test", nil, nil)
	require.NoError(t, err)
}

func TestClient_RequireJWT(t *testing.T) {
	assert.NoError(t, client.New("http://x", nil).RequireJWT())

	jwtClient := client.New("http://x", client.NewAuthResolver("", "", &client.Tokens{AccessToken: "jwt"}))
	assert.NoError(t, jwtClient.RequireJWT())

	apiKeyClient := client.New("http://x", client.NewAuthResolver("sk_test", "", nil))
	assert.ErrorIs(t, apiKeyClient.RequireJWT(), client.ErrJWTAuthRequired)
}

func TestClient_MapExitCode(t *testing.T) {
	assert.Equal(t, 0, client.MapExitCode(200))
	assert.Equal(t, 0, client.MapExitCode(201))
	assert.Equal(t, 1, client.MapExitCode(400))
	assert.Equal(t, 2, client.MapExitCode(401))
	assert.Equal(t, 3, client.MapExitCode(403))
	assert.Equal(t, 4, client.MapExitCode(404))
	assert.Equal(t, 5, client.MapExitCode(409))
	assert.Equal(t, 6, client.MapExitCode(429))
	assert.Equal(t, 1, client.MapExitCode(500))
}

func TestClient_TimeoutIsErrTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()

	c := client.New(srv.URL, nil).WithTimeouts(50*time.Millisecond, time.Second)
	_, err := c.Get("/slow", nil, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, client.ErrTimeout)
}

// An error body is an object: decoding it into a list must not mask the
// status, the caller renders the API error from resp.Body.
func TestClient_ErrorBodyDoesNotFitListOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"forbidden","message":"insufficient permissions"}`))
	}))
	defer srv.Close()

	c := client.New(srv.URL, nil)
	var result []map[string]string
	resp, err := c.Get("/tenants", nil, &result)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
	assert.Contains(t, string(resp.Body), "insufficient permissions")
}

func TestClient_UserAgent(t *testing.T) {
	assert.Regexp(t, `^ostra/0\.11\.0 \(\w+; \w+\)$`, client.UserAgent("v0.11.0"))
	assert.Regexp(t, `^ostra/dev \(`, client.UserAgent("dev"))

	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.UserAgent())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := client.New(srv.URL, nil).WithUserAgent("ostra/1.2.3 (linux; amd64)")
	_, err := c.Get("/x", nil, nil)
	require.NoError(t, err)
	req, _ := http.NewRequest("GET", srv.URL+"/y", nil)
	resp, err := c.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	stream, err := c.Stream(t.Context(), "/z", nil, "")
	require.NoError(t, err)
	stream.Body.Close()

	assert.Equal(t, []string{"ostra/1.2.3 (linux; amd64)", "ostra/1.2.3 (linux; amd64)", "ostra/1.2.3 (linux; amd64)"}, seen)
}
