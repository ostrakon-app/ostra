package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/config"
	"github.com/ostrakon-app/ostra/internal/output"
	"github.com/ostrakon-app/ostra/internal/update"
)

// exitUpdateAvailable is the exit code of `update --check` when a newer
// release is served. Errors keep the usual codes (1, 7 for a timeout).
const exitUpdateAvailable = 10

var (
	flagUpdateCheck   bool
	flagUpdateVersion string
	flagUpdateForce   bool

	// Seams for tests: the binary to replace, the platform and the running
	// version.
	updateExecutable     = realExecutable
	updateGOOS           = runtime.GOOS
	updateGOARCH         = runtime.GOARCH
	updateCurrentVersion = func() string {
		bi, _ := debug.ReadBuildInfo()
		return resolveVersion(Version, Commit, BuildDate, bi).Version
	}
)

// updateResult is what `update -o json` prints.
type updateResult struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"update_available"`
	Updated         bool   `json:"updated"`
}

// realExecutable is the file the running binary lives in, symlinks resolved, so
// the replacement lands on the real file and not on a link to it.
func realExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update ostra to the latest release",
	Long: `Update replaces the running ostra with the latest release of ostrakon-app/ostra
(<base>/latest/download/VERSION), after checking the archive against SHA256SUMS.

The base URL is OSTRA_BASE_URL or https://github.com/ostrakon-app/ostra/releases. No API key or
token is ever sent there.

With --check, nothing is installed. Exit codes: 0 up to date, 10 update
available, 1 (or 7 on timeout) error.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		return runUpdate(ctx)
	},
}

func init() {
	updateCmd.Flags().BoolVar(&flagUpdateCheck, "check", false, "Only report whether an update exists (exit 10 when one does)")
	updateCmd.Flags().StringVar(&flagUpdateVersion, "version", "", "Install this version (must be the latest release; use install.sh with OSTRA_VERSION for another)")
	updateCmd.Flags().BoolVar(&flagUpdateForce, "force", false, "Update a dev build, and reinstall the latest release even when not newer")
	rootCmd.AddCommand(updateCmd)
}

func runUpdate(ctx context.Context) error {
	current := updateCurrentVersion()
	cur, isRelease := update.ParseRelease(current)
	if !isRelease && !flagUpdateForce {
		return fmt.Errorf("this is a dev build (version %q): update only replaces release builds, "+
			"install one with the install script or pass --force", current)
	}
	if flagUpdateVersion != "" && !update.ValidVersion(flagUpdateVersion) {
		return fmt.Errorf("invalid version %q, expected something like v0.7.0", flagUpdateVersion)
	}

	base := update.DefaultBaseURL
	if v := config.Getenv("BASE_URL"); v != "" {
		base = v
	}
	if err := update.ValidBaseURL(base); err != nil {
		return fmt.Errorf("OSTRA_BASE_URL: %w", err)
	}
	u := update.New(base, updateGOOS, updateGOARCH, cfg.Timeout, cfg.ConnectTimeout)
	if err := u.CheckPlatform(); err != nil {
		return err
	}

	latest, err := u.Latest(ctx)
	if err != nil {
		return err
	}
	if flagUpdateVersion != "" && flagUpdateVersion != latest {
		return fmt.Errorf("only the latest release (%s) can be installed with update, not %s: "+
			"for another version run install.sh with OSTRA_VERSION or `go install ...@<version>`",
			latest, flagUpdateVersion)
	}

	// Newer means strictly greater. A dev build (forced) always counts as
	// behind; a remote that is not vX.Y.Z cannot be compared.
	newer := !isRelease
	if isRelease {
		rem, ok := update.ParseRelease(latest)
		if !ok && !flagUpdateForce {
			return fmt.Errorf("the latest release is %s, which is not a vX.Y.Z release: use --force to install it", latest)
		}
		newer = ok && update.Compare(rem, cur) > 0
	}
	res := updateResult{Current: current, Latest: latest, UpdateAvailable: newer}

	if flagUpdateCheck {
		if err := printUpdate(res, checkLine(res)); err != nil {
			return err
		}
		if newer {
			return &exitError{code: exitUpdateAvailable, silent: true}
		}
		return nil
	}

	if !newer && !flagUpdateForce {
		return printUpdate(res, notNewerLine(res))
	}

	exe, err := updateExecutable()
	if err != nil {
		return fmt.Errorf("locate the running binary: %w", err)
	}
	if err := u.Install(ctx, latest, exe); err != nil {
		return err
	}
	res.Updated = true
	return printUpdate(res, fmt.Sprintf("%s -> %s", current, latest))
}

func checkLine(r updateResult) string {
	if r.UpdateAvailable {
		return fmt.Sprintf("%s -> %s available", r.Current, r.Latest)
	}
	return notNewerLine(r)
}

func notNewerLine(r updateResult) string {
	if r.Current == r.Latest {
		return fmt.Sprintf("up to date (%s)", r.Current)
	}
	return fmt.Sprintf("up to date (%s is newer than the latest release %s, not downgrading)", r.Current, r.Latest)
}

// printUpdate prints the result: JSON with -o json, the line otherwise, nothing
// with --quiet.
func printUpdate(r updateResult, line string) error {
	if outFormat == "json" {
		return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(r)
	}
	if !flagQuiet {
		fmt.Println(line)
	}
	return nil
}
