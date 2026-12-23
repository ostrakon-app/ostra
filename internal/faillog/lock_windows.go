//go:build windows

package faillog

// Lock is a no-op on Windows: the callers are best effort there.
func Lock(string) (func(), error) { return func() {}, nil }

// TryLock is a no-op on Windows, like Lock.
func TryLock(string) (func(), bool, error) { return func() {}, true, nil }
