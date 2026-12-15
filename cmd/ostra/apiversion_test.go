package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/config"
)

// TestMain turns the API version check off: it adds a /system/info request that
// the tests of the other commands do not expect. The version tests turn it on.
func TestMain(m *testing.M) {
	os.Setenv("OSTRA_NO_VERSION_CHECK", "1")
	os.Exit(m.Run())
}

func TestAPITooOld(t *testing.T) {
	for version, want := range map[string]bool{
		"v0.10.9":      true,
		"0.10.9":       true,
		"v0.8.7":       true,
		"v0.11.0":      false,
		"v0.11.1":      false,
		"v1.0.0":       false,
		"v0.11.0-rc.1": true,
		"dev":          false,
		"unknown":      false,
		"":             false,
	} {
		assert.Equal(t, want, apiTooOld(version), version)
	}
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w
	defer func() { os.Stderr = old }()

	fn()

	require.NoError(t, w.Close())
	os.Stderr = old
	var buf bytes.Buffer
	_, err = io.Copy(&buf, r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	return buf.String()
}

// versionEnv is a stubbed API whose /system/info answers with a fixed status
// and body; every other route answers an empty list. It keeps one HOME, so
// the check cache lives from one run to the next.
type versionEnv struct {
	t    *testing.T
	mu   sync.Mutex
	seen []string
}

func newVersionEnv(t *testing.T, infoStatus int, infoBody string, checkOn bool) *versionEnv {
	t.Helper()
	resetSendState(t)
	e := &versionEnv{t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.seen = append(e.seen, r.URL.Path)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/system/info" {
			w.WriteHeader(infoStatus)
			_, _ = w.Write([]byte(infoBody))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OSTRA_ENDPOINT", srv.URL)
	t.Setenv("OSTRA_API_KEY", "sk_test")
	if checkOn {
		t.Setenv("OSTRA_NO_VERSION_CHECK", "")
	}
	return e
}

// run executes `triggers list` and returns the paths requested during that run
// and what it wrote to stderr.
func (e *versionEnv) run() (paths []string, stderr string) {
	e.t.Helper()
	e.mu.Lock()
	e.seen = nil
	e.mu.Unlock()

	stderr = captureStderr(e.t, func() {
		rootCmd.SetArgs([]string{"triggers", "list"})
		var err error
		captureStdout(e.t, func() { err = rootCmd.Execute() })
		require.NoError(e.t, err, "the version check must never fail a command")
	})

	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.seen...), stderr
}

func TestAPIVersionCheck(t *testing.T) {
	t.Run("an older API warns on stderr and the command still succeeds", func(t *testing.T) {
		e := newVersionEnv(t, http.StatusOK, `{"version":"v0.8.6"}`, true)

		paths, stderr := e.run()

		assert.Equal(t, []string{"/triggers", "/system/info"}, paths)
		assert.Contains(t, stderr, "the API reports version v0.8.6")
		assert.Contains(t, stderr, "expects "+minAPIVersion)
	})

	t.Run("a current API prints nothing", func(t *testing.T) {
		e := newVersionEnv(t, http.StatusOK, `{"version":"v0.11.0"}`, true)

		paths, stderr := e.run()

		assert.Equal(t, []string{"/triggers", "/system/info"}, paths)
		assert.Empty(t, stderr)
	})

	t.Run("a dev API prints nothing", func(t *testing.T) {
		e := newVersionEnv(t, http.StatusOK, `{"version":"dev"}`, true)

		_, stderr := e.run()

		assert.Empty(t, stderr)
	})

	// Any HTTP answer stamps the cache: an API without /system/info (404) or a
	// failing one (5xx) is not asked again on every command.
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("a %d system/info is ignored and not retried within a day", status), func(t *testing.T) {
			e := newVersionEnv(t, status, `{"error":"boom"}`, true)

			paths, stderr := e.run()
			assert.Equal(t, []string{"/triggers", "/system/info"}, paths)
			assert.Empty(t, stderr)

			_, err := os.ReadFile(filepath.Join(config.Dir(), apiVersionCheckFile))
			require.NoError(t, err, "the check time is written")

			paths, stderr = e.run()
			assert.Equal(t, []string{"/triggers"}, paths)
			assert.Empty(t, stderr)
		})
	}

	t.Run("a successful check is not repeated within a day", func(t *testing.T) {
		e := newVersionEnv(t, http.StatusOK, `{"version":"v0.8.6"}`, true)

		_, stderr := e.run()
		require.Contains(t, stderr, "the API reports version v0.8.6")

		paths, stderr := e.run()
		assert.Equal(t, []string{"/triggers"}, paths)
		assert.Empty(t, stderr)
	})

	t.Run("OSTRA_NO_VERSION_CHECK turns it off", func(t *testing.T) {
		e := newVersionEnv(t, http.StatusOK, `{"version":"v0.8.6"}`, false)

		paths, stderr := e.run()

		assert.Equal(t, []string{"/triggers"}, paths)
		assert.Empty(t, stderr)
	})
}
