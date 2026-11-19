//go:build windows

package faillog

// lock is a no-op on Windows: the log is best effort there.
func lock(string) (func(), error) { return func() {}, nil }
