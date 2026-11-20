package stream_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hokanosekai/becounted/api/internal/cli/client"
	"github.com/hokanosekai/becounted/api/internal/cli/stream"
)

func TestReader_Next(t *testing.T) {
	body := ": comment\r\n" +
		"event: connected\r\ndata: {\"a\":1}\r\n\r\n" +
		"data: line1\ndata: line2\nid: 7\n\n" +
		"data:nospace\n\n" +
		": keepalive only\n\n" +
		"event: orphan\n\n" +
		"retry: 100\nunknown: x\ndata\n\n" +
		"event: cut\ndata: never dispatched"

	r := stream.NewReader(strings.NewReader(body), "")
	var got []stream.Event
	for {
		ev, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		got = append(got, ev)
	}

	assert.Equal(t, []stream.Event{
		{Type: "connected", Data: `{"a":1}`},
		{Type: "message", Data: "line1\nline2", ID: "7"},
		{Type: "message", Data: "nospace", ID: "7"},
		{Type: "message", Data: "", ID: "7"},
	}, got)
}

func okStream(w http.ResponseWriter, frames string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, frames)
	w.(http.Flusher).Flush()
}

func opener(srv *httptest.Server) stream.Opener {
	return func(ctx context.Context, lastID string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		return http.DefaultClient.Do(req)
	}
}

var fast = stream.Options{MinBackoff: time.Millisecond, MaxBackoff: 4 * time.Millisecond}

func TestFollow_ReconnectsAndResumesWithLastEventID(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Last-Event-ID"))
		n := len(seen)
		mu.Unlock()
		switch n {
		case 1:
			okStream(w, "id: a1\ndata: one\n\n") // then the server drops the connection
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			okStream(w, "id: a2\ndata: two\n\n")
			<-r.Context().Done()
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var data []string
	var retries int
	opt := fast
	opt.OnRetry = func(error, time.Duration) { retries++ }

	err := stream.Follow(ctx, opener(srv), func(ev stream.Event) error {
		data = append(data, ev.Data)
		if ev.Data == "two" {
			cancel()
		}
		return nil
	}, opt)

	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two"}, data)
	assert.Equal(t, 2, retries)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"", "a1", "a1"}, seen)
}

func TestFollow_RetriesConnectionRefused(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens any more

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var retries int
	opt := fast
	opt.OnRetry = func(err error, _ time.Duration) {
		retries++
		if retries == 3 {
			cancel()
		}
	}
	open := func(ctx context.Context, _ string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		return http.DefaultClient.Do(req)
	}

	require.NoError(t, stream.Follow(ctx, open, func(stream.Event) error { return nil }, opt))
	assert.Equal(t, 3, retries)
}

func TestFollow_BackoffDoublesAndCaps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var waits []time.Duration
	opt := stream.Options{MinBackoff: time.Millisecond, MaxBackoff: 4 * time.Millisecond, StableAfter: time.Hour}
	opt.OnRetry = func(_ error, w time.Duration) {
		waits = append(waits, w)
		if len(waits) == 5 {
			cancel()
		}
	}

	require.NoError(t, stream.Follow(ctx, opener(srv), func(stream.Event) error { return nil }, opt))
	ms := time.Millisecond
	assert.Equal(t, []time.Duration{ms, 2 * ms, 4 * ms, 4 * ms, 4 * ms}, waits)
}

func TestFollow_NonRetryableStatus(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"nope"}`)
		}))

		err := stream.Follow(context.Background(), opener(srv), func(stream.Event) error { return nil }, fast)

		var se *stream.StatusError
		require.ErrorAs(t, err, &se)
		assert.Equal(t, status, se.Status)
		assert.JSONEq(t, `{"error":"nope"}`, string(se.Body))
		srv.Close()
	}
}

func TestFollow_HandlerErrorStops(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		okStream(w, "data: x\n\n")
	}))
	defer srv.Close()

	boom := errors.New("boom")
	err := stream.Follow(context.Background(), opener(srv), func(stream.Event) error { return boom }, fast)
	assert.ErrorIs(t, err, boom)
}

func TestFollow_LocalErrorIsFatal(t *testing.T) {
	var opens, retries int
	opt := fast
	opt.OnRetry = func(error, time.Duration) { retries++ }
	local := &client.LocalError{Path: "/cfg/auth.json", Err: errors.New("permission denied")}
	open := func(context.Context, string) (*http.Response, error) {
		opens++
		return nil, fmt.Errorf("open: %w", local)
	}

	err := stream.Follow(context.Background(), open, func(stream.Event) error { return nil }, opt)

	var le *client.LocalError
	require.ErrorAs(t, err, &le)
	assert.Equal(t, "/cfg/auth.json", le.Path)
	assert.Equal(t, 1, opens, "a local error must not be retried")
	assert.Zero(t, retries)
}
