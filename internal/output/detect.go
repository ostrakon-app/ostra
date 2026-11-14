package output

import (
	"os"

	"github.com/mattn/go-isatty"
)

// IsTTY returns true if stdout is a terminal.
func IsTTY() bool {
	return isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
}

// ResolveFormat determines the output format.
// Priority: explicit flag > TTY detection.
func ResolveFormat(flag string, isTTY bool) string {
	if flag != "" {
		return flag
	}
	if isTTY {
		return "table"
	}
	return "json"
}
