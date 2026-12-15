package ssologin

import (
	"context"
	"errors"
	"time"
)

// Device grant errors (RFC 8628 section 3.5).
var (
	ErrDenied  = errors.New("the login request was denied")
	ErrExpired = errors.New("the login request expired")
)

const (
	// DefaultInterval is used when the API sends no usable interval.
	DefaultInterval = 5 * time.Second
	// SlowDownStep is added to the interval on slow_down.
	SlowDownStep = 5 * time.Second
	// maxTransportErrors consecutive network failures end the polling.
	maxTransportErrors = 3
)

// Poll outcomes the poll function reports for a 400 answer.
const (
	Pending  = "authorization_pending"
	SlowDown = "slow_down"
	Denied   = "access_denied"
	Expired  = "expired_token"
)

// fatalError marks a poll failure that retrying cannot fix.
type fatalError struct{ err error }

func (e *fatalError) Error() string { return e.err.Error() }
func (e *fatalError) Unwrap() error { return e.err }

// Fatal wraps err so Run returns it at once instead of counting it toward the
// transport retries. Only network errors and 5xx should stay plain.
func Fatal(err error) error { return &fatalError{err} }

// DefaultExpiresIn bounds the polling when the API sends no usable expires_in.
const DefaultExpiresIn = 15 * time.Minute

// PollFunc asks the API once. It returns done=true when the session was
// obtained (the caller keeps the tokens), otherwise the error code of the
// answer. A non-nil err is a transport or unexpected failure.
type PollFunc func(ctx context.Context) (done bool, code string, err error)

// Poller runs the device grant polling loop. Sleep and Now are injectable so
// tests need no real time.
type Poller struct {
	Interval  time.Duration
	ExpiresIn time.Duration
	Sleep     func(ctx context.Context, d time.Duration) error
	Now       func() time.Time
}

// RealSleep waits d or until ctx ends.
func RealSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run polls until success (nil), denial (ErrDenied), expiry (ErrExpired) or a
// failure. It waits one interval before the first poll and adds SlowDownStep
// to the interval on every slow_down.
func (p Poller) Run(ctx context.Context, poll PollFunc) error {
	sleep, now := p.Sleep, p.Now
	if sleep == nil {
		sleep = RealSleep
	}
	if now == nil {
		now = time.Now
	}
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	expires := p.ExpiresIn
	if expires <= 0 {
		expires = DefaultExpiresIn
	}
	deadline := now().Add(expires)

	transport := 0
	for {
		if err := sleep(ctx, interval); err != nil {
			return err
		}
		if now().After(deadline) {
			return ErrExpired
		}
		done, code, err := poll(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var fe *fatalError
			if errors.As(err, &fe) {
				return fe.err
			}
			transport++
			if transport >= maxTransportErrors {
				return err
			}
			continue
		}
		transport = 0
		if done {
			return nil
		}
		switch code {
		case Pending:
		case SlowDown:
			interval += SlowDownStep
		case Denied:
			return ErrDenied
		case Expired:
			return ErrExpired
		default:
			return errors.New("unexpected answer from the API: " + code)
		}
	}
}
