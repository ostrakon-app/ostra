package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hookEnv isolates a hook run and makes the detached delivery run in process.
func hookEnv(t *testing.T) (home string, specs *[]detachSpec) {
	t.Helper()
	noEndpointEnv(t)
	resetFlagSet(hookCmd)
	home = os.Getenv("HOME")
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	t.Setenv("OSTRA_HOOK_API_KEY", "")
	t.Setenv("OSTRA_HOOK_CONFIG", "")

	specs = &[]detachSpec{}
	prevDetach, prevStdin := detachFn, stdin
	detachFn = func(spec detachSpec) error {
		*specs = append(*specs, spec)
		return nil
	}
	t.Cleanup(func() {
		detachFn, stdin = prevDetach, prevStdin
		resetFlagSet(hookCmd)
		resetRootFlags(t)
	})
	return home, specs
}

// runHook runs `ostra args...` with payload on stdin.
func runHook(t *testing.T, payload string, args ...string) (code int, out, errOut string) {
	t.Helper()
	resetFlagSet(hookCmd)
	stdin = strings.NewReader(payload)
	errOut = captureStderr(t, func() { out = captureStdout(t, func() { code = run(args) }) })
	return code, out, errOut
}

func TestHookAlwaysExitsZeroAndSaysNothing(t *testing.T) {
	home, _ := hookEnv(t)
	// A broken ostra config and key file must not matter.
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".config", "ostra"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".config", "ostra", "config.yaml"), []byte(": not yaml ["), 0o600))
	t.Setenv("OSTRA_API_KEY_FILE", filepath.Join(home, "nope"))

	for _, args := range [][]string{
		{"hook"},
		{"hook", "codex"},
		{"hook", "codex", "Stop"},
		{"hook", "codex", "NoSuchEvent"},
		{"hook", "nobody", "Stop"},
		{"hook", "codex", "Stop", "extra"},
		{"hook", "codex", "Stop", "--bogus"},
		{"--bogus", "hook", "codex", "Stop"},
		{"--timeout", "soon", "hook", "codex", "Stop"},
		{"--output", "csv", "hook", "codex", "Stop"},
		{"hook", "--deliver"},
	} {
		for _, payload := range []string{"", "{", `{"session_id":"s"}`} {
			code, out, errOut := runHook(t, payload, args...)
			assert.Equal(t, 0, code, "%v %q", args, payload)
			assert.Empty(t, out, "%v", args)
			assert.Empty(t, errOut, "%v", args)
		}
	}
}

func TestAgentHook(t *testing.T) {
	for line, want := range map[string]bool{
		"hook codex Stop": true, "-q hook codex Stop": true, "--endpoint x hook codex Stop": true,
		"events send hook": false, "--endpoint hook events list": false, "triggers list": false, "": false,
	} {
		assert.Equal(t, want, agentHook(strings.Fields(line)), line)
	}
}

func TestHookDetachesTheSendWithoutTheKey(t *testing.T) {
	_, specs := hookEnv(t)
	const key = "hook-test-value"
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-API-Key"))
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[{"id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","slug":"codex-user-prompt","group_id":"x"}]`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	t.Setenv("OSTRA_HOOK_API_KEY", key)
	t.Setenv("OSTRA_ENDPOINT", srv.URL+"/api/v1")

	code, out, _ := runHook(t, `{"session_id":"s","turn_id":"t"}`, "hook", "codex", "UserPromptSubmit")
	assert.Equal(t, 0, code)
	assert.Empty(t, out)
	assert.Empty(t, seen, "the hook process sends nothing itself")
	require.Len(t, *specs, 1)
	spec := (*specs)[0]
	assert.Equal(t, []string{"hook", "--deliver"}, spec.Args)
	assert.Empty(t, spec.Env)
	assert.False(t, bytes.Contains(spec.Payload, []byte(key)))

	code, out, _ = runHook(t, string(spec.Payload), spec.Args...)
	assert.Equal(t, 0, code)
	assert.Empty(t, out)
	assert.Contains(t, seen, "POST /api/v1/triggers/7c9e6679-7425-40de-944b-e07fc1f90ae7/events "+key)
}

func TestHookSessionStartPrintsOneSystemMessage(t *testing.T) {
	hookEnv(t)
	code, out, errOut := runHook(t, `{"session_id":"s","source":"startup"}`, "hook", "codex", "SessionStart")
	assert.Equal(t, 0, code)
	assert.Empty(t, errOut)
	assert.True(t, strings.HasPrefix(out, `{"systemMessage":"Ostrakon: `), out)
	assert.Equal(t, 1, strings.Count(out, "\n"))
}

// The hook comes back while its stdin is still open.
func TestHookDoesNotWaitForTheEndOfStdin(t *testing.T) {
	_, specs := hookEnv(t)
	t.Setenv("OSTRA_HOOK_API_KEY", "hook-test-value")
	t.Setenv("OSTRA_ENDPOINT", "http://127.0.0.1:1/api/v1")
	r, w := io.Pipe()
	defer w.Close()
	go func() { _, _ = io.WriteString(w, `{"session_id":"s","reason":"other"}`) }()
	stdin = r
	start := time.Now()
	assert.Equal(t, 0, run([]string{"hook", "codex", "SessionEnd"}))
	assert.Less(t, time.Since(start), time.Second)
	assert.Len(t, *specs, 1)
}
