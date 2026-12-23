//go:build !windows

package faillog

import (
	"errors"
	"os"
	"syscall"
)

// Lock takes an exclusive flock on path and returns the release func.
func Lock(path string) (func(), error) {
	unlock, _, err := flock(path, syscall.LOCK_EX)
	return unlock, err
}

// TryLock is Lock without waiting: ok is false when another process holds it.
func TryLock(path string) (unlock func(), ok bool, err error) {
	unlock, ok, err = flock(path, syscall.LOCK_EX|syscall.LOCK_NB)
	return unlock, ok, err
}

func flock(path string, how int) (func(), bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, true, nil
}
