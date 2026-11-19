// Package faillog is the capped failure log used by bctl hook mode.
package faillog

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultPath returns $XDG_STATE_HOME/bctl/failed.log, falling back to
// ~/.local/state/bctl/failed.log.
func DefaultPath() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "bctl", "failed.log")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "bctl", "failed.log")
}

// Append writes one line to the log and trims it to the last maxLines lines
// (0 disables trimming). Newlines in msg are flattened so one failure is one
// line.
func Append(path string, maxLines int, trigger, msg string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create fail log dir: %w", err)
	}
	msg = strings.NewReplacer("\r", " ", "\n", " ").Replace(msg)
	line := fmt.Sprintf("%s trigger=%s error=%s\n", time.Now().UTC().Format(time.RFC3339), trigger, msg)

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("open fail log: %w", err)
	}
	_, werr := f.WriteString(line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write fail log: %w", werr)
	}
	return trim(path, maxLines)
}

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
	kept := bytes.Join(lines[len(lines)-maxLines:], nil)
	if err := os.WriteFile(path, kept, 0600); err != nil {
		return fmt.Errorf("trim fail log: %w", err)
	}
	return nil
}
