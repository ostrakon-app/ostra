package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hokanosekai/becounted/api/internal/cli/config"
	"github.com/hokanosekai/becounted/api/internal/cli/stream"
)

const streamFrames = ": hello\n\n" +
	"event: connected\ndata: {\"type\":\"connected\",\"client_id\":\"c\",\"subscriptions\":[]}\n\n" +
	"event: heartbeat\ndata: {\"type\":\"heartbeat\"}\n\n" +
	"event: event\ndata: {\"id\":\"1\",\"type\":\"event\",\"trigger_id\":\"" + testTrigger + "\",\"event_time\":\"2026-11-20T10:00:00Z\",\"metadata\":{\"b\":2,\"a\":\"x y\"}}\n\n" +
	"event: event\ndata: {\"id\":\"2\",\"type\":\"batch_event\",\"trigger_id\":\"" + testTrigger + "\",\"event_count\":5,\"event_time\":\"2026-11-20T10:00:01Z\"}\n\n"

type streamServer struct {
	mu    sync.Mutex
	paths []string
	keys  []string
	conns int
}

// newStreamEnv serves streamFrames on the first connection (then drops it),
// the same frames again on the second, and holds the third open. status != 0
// answers that status instead.
func newStreamEnv(t *testing.T, status int) (*streamServer, context.Context, context.CancelFunc) {
	t.Helper()
	resetSendState(t)
	resetFlagSet(eventsStreamCmd)
	streamOpts = stream.Options{MinBackoff: time.Millisecond, MaxBackoff: 2 * time.Millisecond}
	t.Cleanup(func() { streamOpts = stream.Options{} })

	ctx, cancel := context.WithCancel(context.Background())
	s := &streamServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/triggers/") {
			_, _ = w.Write([]byte(`{"id":"` + testTrigger + `","name":"signups"}`))
			return
		}
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.keys = append(s.keys, r.Header.Get("X-API-Key"))
		s.conns++
		n := s.conns
		s.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"denied","message":"missing scope"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(streamFrames))
		w.(http.Flusher).Flush()
		if n >= 2 {
			// Second connection delivered: end the command like Ctrl+C would.
			time.AfterFunc(50*time.Millisecond, cancel)
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BCTL_ENDPOINT", srv.URL)
	t.Setenv("BCTL_API_KEY", "sk_test")
	return s, ctx, cancel
}

func runStreamCmd(t *testing.T, ctx context.Context, args ...string) (string, error) {
	t.Helper()
	// cobra keeps the context of a subcommand between Execute calls.
	eventsStreamCmd.SetContext(ctx)
	rootCmd.SetArgs(append([]string{"events", "stream"}, args...))
	var err error
	out := captureStdout(t, func() { err = rootCmd.ExecuteContext(ctx) })
	return out, err
}

func TestEventsStream_HumanReconnectsAndSkipsNoise(t *testing.T) {
	s, ctx, _ := newStreamEnv(t, 0)

	out, err := runStreamCmd(t, ctx, testTrigger, "--output", "table")

	require.NoError(t, err) // Ctrl+C / cancel exits 0
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 4, out) // 2 frames x 2 connections, no heartbeat/connected
	assert.Contains(t, lines[0], "signups  a=x y b=2")
	assert.Contains(t, lines[1], "signups  batch of 5 events")
	assert.NotContains(t, out, "heartbeat")
	assert.NotContains(t, out, "connected")
	assert.Equal(t, []string{"/events/stream/" + testTrigger, "/events/stream/" + testTrigger}, s.paths)
	assert.Equal(t, "sk_test", s.keys[0])
}

func TestEventsStream_JSONIsNDJSON(t *testing.T) {
	_, ctx, _ := newStreamEnv(t, 0)

	out, err := runStreamCmd(t, ctx, "--json")

	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 4)
	assert.JSONEq(t, `{"id":"1","type":"event","trigger_id":"`+testTrigger+`","event_time":"2026-11-20T10:00:00Z","metadata":{"b":2,"a":"x y"}}`, lines[0])
	assert.Equal(t, `"batch_event"`, `"`+strings.Split(strings.Split(lines[1], `"type":"`)[1], `"`)[0]+`"`)
}

func TestEventsStream_AllTriggersAndAlias(t *testing.T) {
	t.Run("no argument", func(t *testing.T) {
		s, ctx, _ := newStreamEnv(t, 0)
		_, err := runStreamCmd(t, ctx, "--json")
		require.NoError(t, err)
		assert.Equal(t, "/events/stream", s.paths[0])
	})
	t.Run("alias", func(t *testing.T) {
		s, ctx, _ := newStreamEnv(t, 0)
		saveConfig(t, func(c *config.Config) { c.Aliases = map[string]string{"signups": testTrigger} })
		_, err := runStreamCmd(t, ctx, "signups", "--json")
		require.NoError(t, err)
		assert.Equal(t, "/events/stream/"+testTrigger, s.paths[0])
	})
	t.Run("unknown alias", func(t *testing.T) {
		s, ctx, _ := newStreamEnv(t, 0)
		_, err := runStreamCmd(t, ctx, "nope", "--json")
		require.Error(t, err)
		assert.Empty(t, s.paths)
	})
}

func TestEventsStream_AuthErrorsExitNonZero(t *testing.T) {
	for status, code := range map[int]int{401: 2, 403: 3} {
		s, ctx, _ := newStreamEnv(t, status)

		_, err := runStreamCmd(t, ctx, "--json")

		require.Error(t, err)
		assert.Equal(t, code, exitCodeFor(err))
		assert.Contains(t, err.Error(), "missing scope")
		if status == 401 {
			assert.Contains(t, err.Error(), "bctl auth login")
		}
		assert.Equal(t, 1, s.conns, "auth errors must not be retried")
	}
}
