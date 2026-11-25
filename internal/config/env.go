package config

import (
	"fmt"
	"io"
	"os"
	"sync"
)

const (
	// EnvPrefix is the prefix of the environment variables the CLI reads.
	EnvPrefix = "OSTRA_"
	// LegacyEnvPrefix is the pre-rename prefix. It is still read as a fallback so
	// an existing setup keeps working; EnvPrefix wins when both are set.
	LegacyEnvPrefix = "BCTL_"
)

var (
	// warnOut receives the deprecation notices.
	warnOut io.Writer = os.Stderr

	warnMu sync.Mutex
	warned = map[string]bool{}
)

// SetWarnOutput redirects the deprecation notices (os.Stderr by default) and
// returns the previous writer. It also forgets which variables were already
// reported, so the next run reports them again.
func SetWarnOutput(w io.Writer) io.Writer {
	warnMu.Lock()
	defer warnMu.Unlock()
	prev := warnOut
	warnOut = w
	warned = map[string]bool{}
	return prev
}

// LookupEnv returns the value of OSTRA_<name>, or of BCTL_<name> when the
// OSTRA_ one is unset or empty. The first non-empty value wins. Using the legacy
// name prints a deprecation notice on stderr, once per variable and process.
func LookupEnv(name string) (string, bool) {
	if v := os.Getenv(EnvPrefix + name); v != "" {
		return v, true
	}
	if v := os.Getenv(LegacyEnvPrefix + name); v != "" {
		warnLegacy(name)
		return v, true
	}
	return "", false
}

// Getenv is LookupEnv without the presence flag.
func Getenv(name string) string {
	v, _ := LookupEnv(name)
	return v
}

func warnLegacy(name string) {
	warnMu.Lock()
	defer warnMu.Unlock()
	if warned[name] {
		return
	}
	warned[name] = true
	fmt.Fprintf(warnOut, "ostra: warning: %s%s is deprecated, rename it to %s%s\n", LegacyEnvPrefix, name, EnvPrefix, name)
}
