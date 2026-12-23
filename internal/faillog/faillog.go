// Package faillog is the capped failure log used by ostra hook mode.
package faillog

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// DefaultPath returns $XDG_STATE_HOME/ostra/failed.log, falling back to
// ~/.local/state/ostra/failed.log.
func DefaultPath() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "ostra", "failed.log")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "ostra", "failed.log")
}

// Append writes one line to the log and trims it to the last maxLines lines
// (0 disables trimming). Control characters (CR, LF, ESC, U+2028...) in trigger
// and msg are replaced by spaces so one failure is always one line. A lock file
// serializes concurrent writers (the detached children of hook mode).
func Append(path string, maxLines int, trigger, msg string) error {
	return appendLine(path, maxLines, trigger, msg, Lock)
}

// AppendWithin is Append for a caller that must not block: the line is lost when
// the lock is still held after wait.
func AppendWithin(path string, maxLines int, trigger, msg string, wait time.Duration) error {
	return appendLine(path, maxLines, trigger, msg, func(lock string) (func(), error) {
		return LockWithin(lock, wait)
	})
}

// ErrLocked is returned when a lock is still held after the wait.
var ErrLocked = errors.New("lock busy")

// LockWithin is Lock giving up with ErrLocked after wait.
func LockWithin(path string, wait time.Duration) (func(), error) {
	deadline := time.Now().Add(wait)
	for {
		unlock, ok, err := TryLock(path)
		switch {
		case err != nil:
			return nil, err
		case ok:
			return unlock, nil
		case !time.Now().Before(deadline):
			return nil, ErrLocked
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func appendLine(path string, maxLines int, trigger, msg string, lock func(string) (func(), error)) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create fail log dir: %w", err)
	}
	_ = os.Chmod(dir, 0700)

	unlock, err := lock(path + ".lock")
	if err != nil {
		return fmt.Errorf("lock fail log: %w", err)
	}
	defer unlock()

	line := fmt.Sprintf("%s trigger=%s error=%s\n", time.Now().UTC().Format(time.RFC3339), sanitize(trigger), sanitize(msg))
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("open fail log: %w", err)
	}
	_ = f.Chmod(0600)
	_, werr := f.WriteString(line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write fail log: %w", werr)
	}
	return trim(path, maxLines)
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

// trim keeps the last maxLines lines, replacing the file atomically.
func trim(path string, maxLines int) error {
	if maxLines <= 0 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read fail log: %w", err)
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	if n := len(lines); n > 0 && len(lines[n-1]) == 0 {
		lines = lines[:n-1]
	}
	if len(lines) <= maxLines {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".failed-*.tmp")
	if err != nil {
		return fmt.Errorf("trim fail log: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(bytes.Join(lines[len(lines)-maxLines:], nil))
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("trim fail log: %w", werr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("trim fail log: %w", err)
	}
	return nil
}
