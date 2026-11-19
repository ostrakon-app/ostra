package main

import (
	"runtime/debug"
	"testing"
)

func buildInfo(mainVersion string, settings map[string]string) *debug.BuildInfo {
	bi := &debug.BuildInfo{Main: debug.Module{Version: mainVersion}}
	for k, v := range settings {
		bi.Settings = append(bi.Settings, debug.BuildSetting{Key: k, Value: v})
	}
	return bi
}

func TestResolveVersion(t *testing.T) {
	vcs := map[string]string{"vcs.revision": "abc1234def", "vcs.time": "2026-11-19T10:00:00Z"}

	tests := []struct {
		name                  string
		version, commit, date string
		bi                    *debug.BuildInfo
		want                  versionInfo
	}{
		{
			name:    "ldflags win over build info",
			version: "v0.7.0", commit: "c0ffee", date: "2026-11-18T00:00:00Z",
			bi:   buildInfo("v9.9.9", vcs),
			want: versionInfo{Version: "v0.7.0", Commit: "c0ffee", BuildDate: "2026-11-18T00:00:00Z"},
		},
		{
			name:    "dev falls back to module version and vcs settings",
			version: "dev",
			bi:      buildInfo("v0.7.0", vcs),
			want:    versionInfo{Version: "v0.7.0", Commit: "abc1234def", BuildDate: "2026-11-19T10:00:00Z"},
		},
		{
			name: "empty version falls back too",
			bi:   buildInfo("v0.7.0", nil),
			want: versionInfo{Version: "v0.7.0"},
		},
		{
			name:    "devel module keeps dev but picks up vcs",
			version: "dev",
			bi:      buildInfo("(devel)", vcs),
			want:    versionInfo{Version: "dev", Commit: "abc1234def", BuildDate: "2026-11-19T10:00:00Z"},
		},
		{
			name:    "no build info keeps dev",
			version: "dev",
			want:    versionInfo{Version: "dev"},
		},
		{
			name: "nothing at all is unknown",
			want: versionInfo{Version: "unknown"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveVersion(tt.version, tt.commit, tt.date, tt.bi)
			if got != tt.want {
				t.Errorf("resolveVersion = %+v, want %+v", got, tt.want)
			}
		})
	}
}
