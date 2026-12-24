package hook

import (
	"errors"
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

	"github.com/ostrakon-app/ostra/internal/faillog"
)

// hold takes a lock the way another process would: on its own descriptor.
func hold(t *testing.T, path string) (release func()) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	unlock, ok, err := faillog.TryLock(path)
	require.NoError(t, err)
	require.True(t, ok)
	release = sync.OnceFunc(unlock)
	t.Cleanup(release)
	return release
}

func holdStateLock(t *testing.T) func() { return hold(t, filepath.Join(cacheDir(), "state", ".lock")) }
func holdFailLog(t *testing.T)          { hold(t, faillog.DefaultPath()+".lock") }

// openStdin gives a payload and never closes the pipe.
func openStdin(t *testing.T, payload string) io.Reader {
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	go func() { _, _ = io.WriteString(w, payload) }()
	return r
}

// timed runs one hook call and fails the test when it does not come back.
func timed(t *testing.T, h *harness, event string, stdin io.Reader) time.Duration {
	t.Helper()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		h.runner.Handle("codex", event, stdin, &strings.Builder{})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the hook blocks")
	}
	return time.Since(start)
}

const endPayload = `{"session_id":"s1","reason":"other"}`

func TestHeldStateLockDoesNotBlock(t *testing.T) {
	h := newHarness(t)
	holdStateLock(t)
	assert.Less(t, timed(t, h, "SessionEnd", strings.NewReader(endPayload)), 2*time.Second)
	assert.Equal(t, []string{"codex-session-stop"}, h.api.slugs(), "the event is still sent")
	assert.Len(t, h.drains, 1, "the counters wait for the lock")
	assert.Empty(t, h.failLog(), "nothing is lost")
}

func TestHeldFailLogLockDoesNotBlock(t *testing.T) {
	h := newHarness(t)
	holdStateLock(t)
	holdFailLog(t)
	assert.Less(t, timed(t, h, "SessionEnd", strings.NewReader(endPayload)), 2*time.Second)
}

func TestStdinLeftOpenDoesNotBlock(t *testing.T) {
	h := newHarness(t)
	assert.Less(t, timed(t, h, "SessionEnd", openStdin(t, endPayload)), 500*time.Millisecond,
		"the end of the JSON value is enough")
	assert.Equal(t, []string{"codex-session-stop"}, h.api.slugs())
	assert.Less(t, timed(t, h, "SessionEnd", openStdin(t, `{"session_id":`)), 2*time.Second)
	assert.Less(t, timed(t, h, "SessionEnd", openStdin(t, "")), 2*time.Second)
	assert.Len(t, h.api.slugs(), 1, "an unfinished payload is ignored")
}

func TestWorstCaseOfSessionEnd(t *testing.T) {
	h := newHarness(t)
	holdStateLock(t)
	holdFailLog(t)
	// The payload is complete only just before the read deadline.
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	go func() {
		time.Sleep(850 * time.Millisecond)
		_, _ = io.WriteString(w, endPayload)
	}()
	took := timed(t, h, "SessionEnd", r)
	t.Logf("worst case: %s", took)
	assert.Less(t, took, 2500*time.Millisecond)
}

func TestWorstCaseOfSessionStart(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(hanging.Close)
	t.Cleanup(func() { close(release) })
	h.config(map[string]any{"api_url": hanging.URL})
	holdStateLock(t)
	holdFailLog(t)
	// The failed start of the delivery waits for the log lock before the probe.
	h.runner.Spawn = func([]byte) error { return errors.New("no process") }
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	go func() {
		time.Sleep(880 * time.Millisecond)
		_, _ = io.WriteString(w, endPayload)
	}()
	took := timed(t, h, "SessionStart", r)
	t.Logf("worst case: %s", took)
	assert.Less(t, took, 2500*time.Millisecond)
}

func TestNoProbeWithoutTimeForIt(t *testing.T) {
	h := newHarness(t)
	s := loadSettings(codex{})
	assert.Empty(t, h.runner.check(codex{}, s, "s1", time.Now().Add(minProbe/2)))
	assert.Zero(t, h.api.count("GET /triggers"))
	// Nothing was marked: the same setup is checked when there is time.
	h.api.status["GET /triggers"] = http.StatusUnauthorized
	assert.Contains(t, h.runner.check(codex{}, s, "s1", time.Now().Add(startBudget)), "401")
}
