package ssologin

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPKCE(t *testing.T) {
	// RFC 7636 appendix B vector.
	assert.Equal(t, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		Challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"))

	v, err := NewVerifier()
	require.NoError(t, err)
	assert.Len(t, v, 43)
	v2, _ := NewVerifier()
	assert.NotEqual(t, v, v2)

	s, err := NewState()
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(s), 16)
	assert.LessOrEqual(t, len(s), 128)
}

func startWait(t *testing.T, state string, timeout time.Duration) (base string, res chan struct {
	code string
	err  error
}) {
	t.Helper()
	ln, uri, err := Listen()
	require.NoError(t, err)
	host, _, _ := net.SplitHostPort(ln.Addr().String())
	assert.Contains(t, []string{"127.0.0.1", "::1"}, host)
	assert.True(t, strings.HasPrefix(uri, "http://127.0.0.1:") || strings.HasPrefix(uri, "http://[::1]:"), uri)
	assert.True(t, strings.HasSuffix(uri, "/"))
	assert.LessOrEqual(t, len(uri), 64)

	res = make(chan struct {
		code string
		err  error
	}, 1)
	go func() {
		c, err := WaitCallback(context.Background(), ln, state, timeout)
		res <- struct {
			code string
			err  error
		}{c, err}
	}()
	return strings.TrimSuffix(uri, "/"), res
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	require.NoError(t, err)
	defer resp.Body.Close()
	buf := make([]byte, 2048)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, string(buf[:n])
}

func TestLoopback_Success(t *testing.T) {
	base, res := startWait(t, "good-state-0123456789", time.Minute)
	status, body := get(t, base+"/?code=abc&state=good-state-0123456789")
	assert.Equal(t, 200, status)
	assert.Contains(t, body, "return to your terminal")
	assert.NotContains(t, body, "abc", "the page never echoes the code")
	r := <-res
	require.NoError(t, r.err)
	assert.Equal(t, "abc", r.code)
}

func TestLoopback_WrongStateIgnored(t *testing.T) {
	base, res := startWait(t, "good-state-0123456789", time.Minute)
	for _, q := range []string{"?code=evil&state=bad", "?code=evil", "?error=access_denied&state=nope"} {
		status, _ := get(t, base+"/"+q)
		assert.Equal(t, 400, status, q)
	}
	select {
	case <-res:
		t.Fatal("a wrong state must not end the wait")
	case <-time.After(50 * time.Millisecond):
	}
	get(t, base+"/?code=real&state=good-state-0123456789")
	r := <-res
	require.NoError(t, r.err)
	assert.Equal(t, "real", r.code)
}

func TestLoopback_ErrorParam(t *testing.T) {
	base, res := startWait(t, "good-state-0123456789", time.Minute)
	get(t, base+"/?error=access_denied&state=good-state-0123456789")
	r := <-res
	var ce *CallbackError
	require.True(t, errors.As(r.err, &ce))
	assert.Equal(t, "access_denied", ce.Code)
	assert.Empty(t, r.code)
}

func TestLoopback_ErrorCodeSanitized(t *testing.T) {
	base, res := startWait(t, "good-state-0123456789", time.Minute)
	get(t, base+"/?error=%1B%5B31mpwn&state=good-state-0123456789")
	r := <-res
	var ce *CallbackError
	require.True(t, errors.As(r.err, &ce))
	assert.Equal(t, "unknown_error", ce.Code)
}

func TestLoopback_OnlyRootAndGet(t *testing.T) {
	base, res := startWait(t, "good-state-0123456789", time.Minute)
	status, _ := get(t, base+"/other?code=x&state=good-state-0123456789")
	assert.Equal(t, 404, status)
	resp, err := http.Post(base+"/?code=x&state=good-state-0123456789", "text/plain", nil)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, 405, resp.StatusCode)
	get(t, base+"/?code=ok&state=good-state-0123456789")
	assert.Equal(t, "ok", (<-res).code)
}

func TestLoopback_SecondRequestAfterSuccess(t *testing.T) {
	base, res := startWait(t, "good-state-0123456789", time.Minute)
	get(t, base+"/?code=first&state=good-state-0123456789")
	r := <-res
	require.NoError(t, r.err)
	assert.Equal(t, "first", r.code)
	// The server is shut down after the first valid callback.
	_, err := http.Get(base + "/?code=second&state=good-state-0123456789")
	assert.Error(t, err)
}

func TestLoopback_Timeout(t *testing.T) {
	_, res := startWait(t, "good-state-0123456789", 30*time.Millisecond)
	assert.ErrorIs(t, (<-res).err, ErrTimeout)
}

func TestLoopback_ContextCancel(t *testing.T) {
	ln, _, err := Listen()
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = WaitCallback(ctx, ln, "s", time.Minute)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestHandler_DoubleDeliveryRefused(t *testing.T) {
	h := &handler{state: "s", ch: make(chan result, 1)}
	do := func() int {
		req, _ := http.NewRequest("GET", "/?code=c&state=s", nil)
		rec := newRecorder()
		h.ServeHTTP(rec, req)
		return rec.code
	}
	assert.Equal(t, 200, do())
	assert.Equal(t, http.StatusGone, do())
	assert.Len(t, h.ch, 1)
}

type recorder struct {
	code int
	hdr  http.Header
}

func newRecorder() *recorder                    { return &recorder{code: 200, hdr: http.Header{}} }
func (r *recorder) Header() http.Header         { return r.hdr }
func (r *recorder) Write(b []byte) (int, error) { return len(b), nil }
func (r *recorder) WriteHeader(c int)           { r.code = c }

type script struct {
	answers []string // "" = done
	i       int
}

func (s *script) poll(context.Context) (bool, string, error) {
	a := s.answers[s.i]
	s.i++
	if a == "" {
		return true, "", nil
	}
	if a == "net" {
		return false, "", errors.New("connection refused")
	}
	return false, a, nil
}

func run(t *testing.T, p Poller, answers ...string) ([]time.Duration, error) {
	t.Helper()
	var slept []time.Duration
	clock := time.Unix(0, 0)
	p.Sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		clock = clock.Add(d)
		return nil
	}
	p.Now = func() time.Time { return clock }
	err := p.Run(context.Background(), (&script{answers: answers}).poll)
	return slept, err
}

func TestPoll_Success(t *testing.T) {
	slept, err := run(t, Poller{Interval: 5 * time.Second, ExpiresIn: 10 * time.Minute}, Pending, Pending, "")
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second}, slept)
}

func TestPoll_SlowDownBackoff(t *testing.T) {
	slept, err := run(t, Poller{Interval: 5 * time.Second, ExpiresIn: time.Hour}, SlowDown, Pending, SlowDown, "")
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{5 * time.Second, 10 * time.Second, 10 * time.Second, 15 * time.Second}, slept)
}

func TestPoll_Denied(t *testing.T) {
	_, err := run(t, Poller{Interval: time.Second}, Pending, Denied)
	assert.ErrorIs(t, err, ErrDenied)
}

func TestPoll_ExpiredToken(t *testing.T) {
	_, err := run(t, Poller{Interval: time.Second}, Expired)
	assert.ErrorIs(t, err, ErrExpired)
}

func TestPoll_LocalDeadline(t *testing.T) {
	_, err := run(t, Poller{Interval: 5 * time.Second, ExpiresIn: 12 * time.Second}, Pending, Pending, Pending)
	assert.ErrorIs(t, err, ErrExpired)
}

func TestPoll_TransportErrors(t *testing.T) {
	_, err := run(t, Poller{Interval: time.Second}, "net", Pending, "net", "net", "net")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "connection refused")
	_, err = run(t, Poller{Interval: time.Second}, "net", "net", "")
	assert.NoError(t, err)
}

func TestPoll_UnknownCode(t *testing.T) {
	_, err := run(t, Poller{Interval: time.Second}, "weird")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "weird")
}

func TestPoll_ContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Poller{Interval: time.Hour}.Run(ctx, func(context.Context) (bool, string, error) { return true, "", nil })
	assert.ErrorIs(t, err, context.Canceled)
}

func TestPoll_FatalNotRetried(t *testing.T) {
	boom := errors.New("too old")
	calls := 0
	err := Poller{Interval: time.Second, Sleep: func(context.Context, time.Duration) error { return nil }}.
		Run(context.Background(), func(context.Context) (bool, string, error) {
			calls++
			return false, "", Fatal(boom)
		})
	assert.Equal(t, boom, err)
	assert.Equal(t, 1, calls)
}

func TestPoll_DefaultDeadline(t *testing.T) {
	_, err := run(t, Poller{Interval: 5 * time.Minute}, Pending, Pending, Pending, Pending)
	assert.ErrorIs(t, err, ErrExpired, "expires_in <= 0 still ends after 15 minutes")
}

func TestLoopback_ErrorPageText(t *testing.T) {
	base, res := startWait(t, "good-state-0123456789", time.Minute)
	_, body := get(t, base+"/?error=access_denied&state=good-state-0123456789")
	assert.Contains(t, body, "Login cancelled")
	<-res
}
