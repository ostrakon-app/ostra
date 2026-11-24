package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const (
	dirName = "ostra"
	// legacyDirName is the config directory of the CLI before it was renamed
	// from bctl to ostra. Its files are still read when the new ones are absent.
	legacyDirName = "bctl"
)

// Notice receives the one-time migration message printed when a file is read
// from the legacy directory. Tests swap it.
var Notice io.Writer = os.Stderr

var noticed sync.Map

// Dir returns ~/.config/ostra.
func Dir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", dirName)
}

func legacyDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", legacyDirName)
}

// FilePath returns where to read and write the named file of the config
// directory (config.yaml, auth.json). It is ~/.config/ostra/<name>, unless only
// ~/.config/bctl/<name> exists: that one is used, with a one-time message on
// Notice explaining how to move it.
func FilePath(name string) string {
	path := filepath.Join(Dir(), name)
	if _, err := os.Stat(path); err == nil {
		return path
	}
	legacy := filepath.Join(legacyDir(), name)
	if _, err := os.Stat(legacy); err != nil {
		return path
	}
	if _, done := noticed.LoadOrStore(legacy, true); !done {
		fmt.Fprintf(Notice, "ostra: reading %s, the bctl config directory is deprecated. "+
			"Move it with: mkdir -p %s && mv %s %s\n", legacy, Dir(), legacy, path)
	}
	return legacy
}
