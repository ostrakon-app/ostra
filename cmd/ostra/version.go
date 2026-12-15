package main

import (
	"fmt"
	"os"
	"runtime/debug"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/output"
)

// versionInfo is what `ostra version` reports.
type versionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	BuildDate string `json:"build_date,omitempty"`
}

// resolveVersion returns the build identity. ldflags values win; when Version is
// empty or "dev" the module version and vcs.* settings of the Go build info fill
// the gaps (go install github.com/.../cmd/ostra@<ref> has no ldflags).
func resolveVersion(version, commit, date string, bi *debug.BuildInfo) versionInfo {
	info := versionInfo{Version: version, Commit: commit, BuildDate: date}

	if (version == "" || version == "dev") && bi != nil {
		info.Version = ""
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			info.Version = v
		}
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if info.Commit == "" {
					info.Commit = s.Value
				}
			case "vcs.time":
				if info.BuildDate == "" {
					info.BuildDate = s.Value
				}
			}
		}
	}

	if info.Version == "" {
		if version != "" {
			info.Version = version
		} else {
			info.Version = "unknown"
		}
	}
	return info
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the ostra version",
	RunE: func(cmd *cobra.Command, args []string) error {
		bi, _ := debug.ReadBuildInfo()
		v := resolveVersion(Version, Commit, BuildDate, bi)

		if flagQuiet {
			fmt.Println(v.Version)
			return nil
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, false)
			return f.WriteObject(v)
		default:
			fmt.Println(v.Version)
			return nil
		}
	},
}

func init() {
	rootCmd.AddCommand(versionCmd)
}

// userAgentString is the User-Agent of every API request: ostra/<version> (<OS>; <arch>).
func userAgentString() string {
	bi, _ := debug.ReadBuildInfo()
	return client.UserAgent(resolveVersion(Version, Commit, BuildDate, bi).Version)
}
