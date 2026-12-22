package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dashToken is an invitation token as the server makes them (base64.URLEncoding
// of 32 bytes: 43 characters and one "=") that starts with prefix.
func dashToken(prefix string) string {
	return prefix + strings.Repeat("a", 43-len(prefix)) + "="
}

// runInvitation runs ostra the way main does (run, not rootCmd.Execute) against a
// stubbed API. It returns the request URIs the stub saw, the exit code, stdout
// and stderr.
func runInvitation(t *testing.T, body string, args ...string) (uris []string, code int, stdout, stderr string) {
	t.Helper()
	resetSendState(t)
	resetCommandTree(tenantsCmd)

	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		uris = append(uris, r.RequestURI)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OSTRA_ENDPOINT", srv.URL)
	t.Setenv("OSTRA_API_KEY", "sk_test")

	r, w, err := os.Pipe()
	require.NoError(t, err)
	old := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = old }()
	stdout = captureStdout(t, func() { code = run(args) })
	os.Stderr = old
	require.NoError(t, w.Close())
	errOut, err := io.ReadAll(r)
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	return uris, code, stdout, string(errOut)
}

const (
	previewJSON = `{"tenant_id":"11111111-1111-1111-1111-111111111111","tenant_name":"Acme","tenant_slug":"acme","role":"member","expires_at":"2026-01-02T03:04:05Z"}`
	joinedJSON  = `{"id":"22222222-2222-2222-2222-222222222222","account_id":"33333333-3333-3333-3333-333333333333","tenant_id":"11111111-1111-1111-1111-111111111111","role":"member","joined_at":"2026-01-02T03:04:05Z"}`
)

var invitationCommands = []struct {
	name, body, path, table string
}{
	{"show", previewJSON, "", "Tenant:     Acme (acme)"},
	{"accept", joinedJSON, "/accept", "Joined tenant 11111111-1111-1111-1111-111111111111 as member"},
}

func TestInvitationTokenStartingWithDash(t *testing.T) {
	flagForms := []struct {
		flags []string
		json  bool
	}{
		{[]string{"-o", "table"}, false},
		{[]string{"-o", "json"}, true},
		{[]string{"-ojson"}, true},
		{[]string{"--output=json"}, true},
		{[]string{"--output", "json"}, true},
	}
	for _, cmd := range invitationCommands {
		for _, prefix := range []string{"-W", "-o", "-h", "-q", "--", "--help"} {
			token := dashToken(prefix)
			head := []string{"tenants", "invitations", cmd.name}
			for _, f := range flagForms {
				for place, args := range map[string][]string{
					"flags after":  slices.Concat(head, []string{token}, f.flags),
					"flags before": slices.Concat(head, f.flags, []string{token}),
					"global first": slices.Concat(f.flags, head, []string{token}),
					"double dash":  slices.Concat(head, f.flags, []string{"--", token}),
				} {
					t.Run(cmd.name+" "+prefix+" "+strings.Join(f.flags, " ")+" "+place, func(t *testing.T) {
						uris, code, out, errOut := runInvitation(t, cmd.body, args...)
						require.Equal(t, 0, code, errOut)
						require.Equal(t, []string{"/tenants/invitations/" + token + cmd.path}, uris)
						if f.json {
							assert.Contains(t, out, `"tenant_id"`)
						} else {
							assert.Contains(t, out, cmd.table)
						}
					})
				}
			}
		}
	}
}

func TestInvitationDashTokenHelp(t *testing.T) {
	for _, cmd := range invitationCommands {
		for _, help := range []string{"--help", "-h"} {
			t.Run(cmd.name+" "+help, func(t *testing.T) {
				uris, code, _, errOut := runInvitation(t, cmd.body,
					"tenants", "invitations", cmd.name, dashToken("-h"), help)
				assert.Equal(t, 0, code, errOut)
				assert.Empty(t, uris)
			})
		}
	}
}

func TestInvitationMistypedFlagSendsNothing(t *testing.T) {
	token := dashToken("-W")
	cases := map[string][]string{
		"unknown long flag":       {"--outptu=json", "tok"},
		"unknown long flag alone": {"--outptu=json"},
		"unknown shorthand":       {"-z", "tok"},
		"too short for a token":   {token[:42] + "="},
		"too long for a token":    {token[:43] + "a="},
		"no padding":              {token[:43] + "a"},
		"wrong alphabet":          {token[:42] + "+="},
		"-o without a value":      {"-o", token},
		"two tokens":              {token, dashToken("--")},
	}
	for _, cmd := range invitationCommands {
		for name, args := range cases {
			t.Run(cmd.name+" "+name, func(t *testing.T) {
				uris, code, _, _ := runInvitation(t, cmd.body,
					append([]string{"tenants", "invitations", cmd.name}, args...)...)
				assert.Equal(t, 1, code)
				assert.Empty(t, uris)
			})
		}
	}
}

// Only show and accept take a token: the same argument elsewhere stays a flag.
func TestDashTokenOnlyForInvitationCommands(t *testing.T) {
	uris, code, _, errOut := runInvitation(t, `{}`, "tenants", "get", dashToken("-W"))
	assert.Equal(t, 1, code)
	assert.Empty(t, uris)
	assert.Contains(t, errOut, "unknown shorthand flag")
}
