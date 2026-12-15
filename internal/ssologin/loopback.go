package ssologin

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"
)

// CallbackTimeout is how long the loopback server waits for the browser.
const CallbackTimeout = 5 * time.Minute

// ErrTimeout is returned when no valid callback arrived in time.
var ErrTimeout = errors.New("timed out waiting for the browser")

// CallbackError is the error the API relayed to the loopback address
// (?error=<code>), for instance access_denied when the user cancelled.
type CallbackError struct{ Code string }

func (e *CallbackError) Error() string { return "login failed: " + e.Code }

var errCodeRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

const cancelledPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>ostra</title></head>
<body><p>Login cancelled, return to your terminal.</p></body></html>
`

const donePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>ostra</title></head>
<body><p>You can close this tab and return to your terminal.</p></body></html>
`

// Listen binds a listener on 127.0.0.1 with a free port, falling back to
// [::1]. It returns the listener and the redirect URI to give to the API.
func Listen() (net.Listener, string, error) {
	var firstErr error
	for _, host := range []string{"127.0.0.1", "[::1]"} {
		ln, err := net.Listen("tcp", host+":0")
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		port := ln.Addr().(*net.TCPAddr).Port
		return ln, fmt.Sprintf("http://%s:%d/", host, port), nil
	}
	return nil, "", fmt.Errorf("listen on loopback: %w", firstErr)
}

type result struct {
	code string
	err  error
}

// handler accepts one valid callback. Requests with a wrong state are refused
// and ignored, so another local process cannot end the wait; after the first
// valid one every request is refused.
type handler struct {
	state string
	mu    sync.Mutex
	done  bool
	ch    chan result
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	q := r.URL.Query()
	got := q.Get("state")
	if subtle.ConstantTimeCompare([]byte(got), []byte(h.state)) != 1 {
		http.Error(w, "invalid state", http.StatusBadRequest)
		return
	}

	page := donePage
	var res result
	if e := q.Get("error"); e != "" {
		if !errCodeRe.MatchString(e) {
			e = "unknown_error"
		}
		res.err = &CallbackError{Code: e}
		page = cancelledPage
	} else if c := q.Get("code"); c != "" {
		res.code = c
	} else {
		http.Error(w, "missing code", http.StatusBadRequest)
		return
	}

	h.mu.Lock()
	first := !h.done
	h.done = true
	h.mu.Unlock()
	if !first {
		http.Error(w, "already used", http.StatusGone)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page))
	h.ch <- res
}

// WaitCallback serves ln until one valid callback arrives (state compared in
// constant time), the context ends or timeout elapses, then shuts the server
// down. It returns the authorization code.
func WaitCallback(ctx context.Context, ln net.Listener, state string, timeout time.Duration) (string, error) {
	h := &handler{state: state, ch: make(chan result, 1)}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(sctx) != nil {
			_ = srv.Close()
		}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-h.ch:
		return res.code, res.err
	case <-timer.C:
		return "", ErrTimeout
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
