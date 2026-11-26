package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
)

// recordedRequest is one request seen by the stubbed API.
type recordedRequest struct {
	Method string
	Path   string
	Query  string
	Body   string
}

type authMode int

const (
	authAPIKey authMode = iota
	authJWT
)

// resetCommandTree puts every flag of cmd and its descendants back to default.
func resetCommandTree(cmd *cobra.Command) {
	resetFlagSet(cmd)
	for _, c := range cmd.Commands() {
		resetCommandTree(c)
	}
}

// runAgainstStub runs ostra with args against a stubbed API. reply maps a
// request to its status and JSON body. It returns the requests the stub saw,
// stdout, and the command error.
func runAgainstStub(t *testing.T, mode authMode, stdinData string, reply func(r *http.Request) (int, string), args ...string) ([]recordedRequest, string, error) {
	t.Helper()
	resetSendState(t)
	resetCommandTree(tenantsCmd)
	resetCommandTree(panesCmd)
	stdin = strings.NewReader(stdinData)
	return execAgainstStub(t, mode, reply, args...)
}

// execAgainstStub is runAgainstStub without the state reset, for tests that
// prepare HOME (a config file with aliases) first.
func execAgainstStub(t *testing.T, mode authMode, reply func(r *http.Request) (int, string), args ...string) ([]recordedRequest, string, error) {
	t.Helper()
	var mu sync.Mutex
	var seen []recordedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, recordedRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(b)})
		mu.Unlock()
		status, body := reply(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OSTRA_ENDPOINT", srv.URL)

	switch mode {
	case authAPIKey:
		t.Setenv("OSTRA_API_KEY", "sk_test")
	case authJWT:
		require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{
			AccessToken:  "jwt-token",
			RefreshToken: "refresh",
			ExpiresIn:    900,
			SavedAt:      time.Now(),
		}))
	}

	rootCmd.SetArgs(args)
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	return seen, out, err
}

// replyWith answers every request with the same status and body.
func replyWith(status int, body string) func(*http.Request) (int, string) {
	return func(*http.Request) (int, string) { return status, body }
}
