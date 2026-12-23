package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/config"
)

const (
	// minAPIVersion is the oldest API this ostra works with. Raise it when a
	// command starts relying on an endpoint or a field a release introduced
	// (0.11.0: SSO login, the loopback and device endpoints).
	minAPIVersion = "v0.11.0"

	// apiVersionCheckTTL spaces the checks of one endpoint: system/info is asked
	// at most once per period, not on every command.
	apiVersionCheckTTL = 24 * time.Hour
	// apiVersionCheckTimeout bounds the check: it must never slow a command down.
	apiVersionCheckTimeout = 2 * time.Second

	apiVersionCheckFile = "api-version-check.json"
)

// apiTooOld reports whether the version the API announced is older than
// minAPIVersion. A version that is not semver (a dev or unknown build) is
// never reported.
func apiTooOld(apiVersion string) bool {
	if len(apiVersion) > 0 && apiVersion[0] != 'v' {
		apiVersion = "v" + apiVersion
	}
	return semver.IsValid(apiVersion) && semver.Compare(apiVersion, minAPIVersion) < 0
}

// apiVersionWarning is the stderr line printed when the API is older than
// minAPIVersion.
func apiVersionWarning(apiVersion string) string {
	return fmt.Sprintf("ostra: warning: the API reports version %s, this ostra expects %s or newer; some commands may fail until the API is updated",
		apiVersion, minAPIVersion)
}

// checkAPIVersion is the post-run hook of every command that talked to the API.
// It asks /system/info (only after a command that sent a request, never in hook mode) (once per apiVersionCheckTTL and endpoint) and warns on
// stderr when the API is older than minAPIVersion. It never fails the command:
// any error (no auth, network, timeout, unreadable cache) is ignored.
// OSTRA_NO_VERSION_CHECK=1 turns it off.
func checkAPIVersion(cmd *cobra.Command) {
	if apiClient == nil || !apiClient.Used() || config.Getenv("NO_VERSION_CHECK") != "" || cmd == hookCmd || cmd == eventsSendCmd && eventHook {
		return
	}

	path := filepath.Join(config.Dir(), apiVersionCheckFile)
	checks := readVersionChecks(path)
	now := time.Now()
	if last, ok := checks[cfg.Endpoint]; ok && now.Sub(time.Unix(last, 0)) < apiVersionCheckTTL {
		return
	}

	ctx, cancel := context.WithTimeout(bg, apiVersionCheckTimeout)
	defer cancel()
	var info apiclient.DtoSystemInfoResponse
	resp, err := respond(&info)(api.GetSystemInfo(ctx))
	if err != nil {
		return
	}

	// Any HTTP answer counts as a check: an API without /system/info (404) or a
	// failing one (5xx) is not asked again on every command.
	checks[cfg.Endpoint] = now.Unix()
	writeVersionChecks(path, checks)

	if resp.StatusCode == http.StatusOK && apiTooOld(info.Version) {
		fmt.Fprintln(os.Stderr, apiVersionWarning(info.Version))
	}
}

// readVersionChecks loads endpoint -> unix time of the last check.
func readVersionChecks(path string) map[string]int64 {
	checks := map[string]int64{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &checks)
	}
	if checks == nil {
		checks = map[string]int64{}
	}
	return checks
}

func writeVersionChecks(path string, checks map[string]int64) {
	data, err := json.Marshal(checks)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}
