// Package stream reads a Server-Sent Events feed for ostra: a frame parser and
// a follow loop that reconnects with backoff.
package stream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
)

// maxLine caps one SSE line (a frame carries one JSON event).
const maxLine = 1 << 20

// Event is one dispatched SSE frame.
type Event struct {
	// Type is the `event:` field, "message" when the frame has none.
	Type string
	// Data is the `data:` lines joined with "\n".
	Data string
	// ID is the last event ID seen on the connection (it persists across
	// frames, as in the EventSource spec).
	ID string
}

// Reader parses an SSE body frame by frame.
type Reader struct {
	sc     *bufio.Scanner
	lastID string
}

// NewReader wraps an SSE body. lastID seeds the persisted event ID.
func NewReader(r io.Reader, lastID string) *Reader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	return &Reader{sc: sc, lastID: lastID}
}

// Next returns the next frame. Comment lines (": ...") and unknown fields are
// skipped, a frame without data is not dispatched, and a frame cut by the end
// of the body is dropped. It returns io.EOF at a clean end of stream.
func (r *Reader) Next() (Event, error) {
	var (
		typ     string
		data    []string
		hasData bool
	)
	for r.sc.Scan() {
		line := r.sc.Text()
		if line == "" {
			if hasData {
				if typ == "" {
					typ = "message"
				}
				return Event{Type: typ, Data: strings.Join(data, "\n"), ID: r.lastID}, nil
			}
			typ = ""
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			typ = value
		case "data":
			data = append(data, value)
			hasData = true
		case "id":
			if !strings.ContainsRune(value, 0) {
				r.lastID = value
			}
		}
	}
	if err := r.sc.Err(); err != nil {
		return Event{}, err
	}
	return Event{}, io.EOF
}

// StatusError is a non-200 answer that must not be retried.
type StatusError struct {
	Status int
	Body   []byte
}

func (e *StatusError) Error() string { return fmt.Sprintf("stream: HTTP %d", e.Status) }

// Opener opens one connection. lastEventID is empty until a frame carried an ID.
type Opener func(ctx context.Context, lastEventID string) (*http.Response, error)

// Options tunes Follow. Zero values pick the defaults.
type Options struct {
	// MinBackoff and MaxBackoff bound the doubling retry delay (1s, 30s).
	MinBackoff, MaxBackoff time.Duration
	// StableAfter is how long a connection must stay up to reset the backoff (10s).
	StableAfter time.Duration
	// OnRetry is told why the stream dropped and how long Follow waits.
	OnRetry func(err error, wait time.Duration)
}

// Follow delivers the frames of the feed to handle, reconnecting with
// exponential backoff when the connection fails or ends (network drop, server
// restart). Last-Event-ID is sent on reconnect once the server has sent an ID.
// It returns nil when ctx is cancelled, a *StatusError on a non-retryable HTTP
// status (anything but 429 and 5xx), a *client.LocalError when the open hits a
// local failure (retrying cannot fix it), or the error of handle.
func Follow(ctx context.Context, open Opener, handle func(Event) error, opt Options) error {
	if opt.MinBackoff <= 0 {
		opt.MinBackoff = time.Second
	}
	if opt.MaxBackoff <= 0 {
		opt.MaxBackoff = 30 * time.Second
	}
	if opt.MaxBackoff < opt.MinBackoff {
		opt.MaxBackoff = opt.MinBackoff
	}
	if opt.StableAfter <= 0 {
		opt.StableAfter = 10 * time.Second
	}

	var lastID string
	backoff := opt.MinBackoff
	for {
		started := time.Now()
		cause, err := session(ctx, open, handle, &lastID)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		if time.Since(started) >= opt.StableAfter {
			backoff = opt.MinBackoff
		}
		if opt.OnRetry != nil {
			opt.OnRetry(cause, backoff)
		}
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
		if backoff *= 2; backoff > opt.MaxBackoff {
			backoff = opt.MaxBackoff
		}
	}
}

// session runs one connection. It returns (cause, nil) when the caller should
// reconnect and (_, err) when Follow must stop.
func session(ctx context.Context, open Opener, handle func(Event) error, lastID *string) (error, error) {
	resp, err := open(ctx, *lastID)
	if err != nil {
		var le *client.LocalError
		if errors.As(err, &le) {
			return nil, err
		}
		return err, nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			return fmt.Errorf("HTTP %d", resp.StatusCode), nil
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return nil, &StatusError{Status: resp.StatusCode, Body: body}
	}

	rd := NewReader(resp.Body, *lastID)
	for {
		ev, err := rd.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("stream closed by the server"), nil
			}
			return err, nil
		}
		*lastID = ev.ID
		if err := handle(ev); err != nil {
			return nil, err
		}
	}
}
