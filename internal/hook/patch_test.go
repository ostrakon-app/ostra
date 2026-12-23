package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func toolUse(t *testing.T, tool, cwd string, command any) Input {
	data, err := json.Marshal(m{"session_id": "s", "cwd": cwd, "tool_name": tool,
		"tool_input": m{"command": command}})
	require.NoError(t, err)
	in, ok := codex{}.Parse("PreToolUse", data)
	require.True(t, ok)
	return in
}

func patchOf(lines ...string) string {
	return "*** Begin Patch\n" + strings.Join(lines, "\n") + "\n*** End Patch\n"
}

func TestPatchedFile(t *testing.T) {
	cwd := filepath.FromSlash("/work/repo")
	abs := filepath.FromSlash("/elsewhere/a.go")
	for name, tc := range map[string]struct{ patch, want string }{
		"add":           {patchOf("*** Add File: pkg/a.go", "+x"), "/work/repo/pkg/a.go"},
		"update":        {patchOf("*** Update File: a.go", "@@", "-x", "+y"), "/work/repo/a.go"},
		"delete":        {patchOf("*** Delete File: a.go"), "/work/repo/a.go"},
		"absolute":      {patchOf("*** Add File: "+abs, "+x"), "/elsewhere/a.go"},
		"spaces":        {patchOf("*** Add File: my dir/a b.txt", "+x"), "/work/repo/my dir/a b.txt"},
		"crlf":          {strings.ReplaceAll(patchOf("*** Add File: a.go", "+x"), "\n", "\r\n"), "/work/repo/a.go"},
		"several files": {patchOf("*** Update File: a.go", "@@", "+x", "*** Add File: b.go", "+y"), "/work/repo/a.go"},
		"rename":        {patchOf("*** Update File: a.go", "*** Move to: b.go"), "/work/repo/a.go"},
	} {
		t.Run(name, func(t *testing.T) {
			in := toolUse(t, "apply_patch", cwd, tc.patch)
			assert.Equal(t, filepath.FromSlash(tc.want), in.File)
			assert.Empty(t, in.Program)
		})
	}
}

// Doubt gives an empty file: nothing else of a patch may leave.
func TestPatchInDoubtGivesNoFile(t *testing.T) {
	for name, patch := range map[string]any{
		"not a patch":          "rm -rf secret",
		"empty":                "",
		"no begin":             "*** Add File: secret\n+x\n*** End Patch\n",
		"not begun":            "junk\n*** Add File: secret\n*** End Patch",
		"no end":               "*** Begin Patch\n*** Add File: secret\n+x\n",
		"header in a content":  patchOf("+*** Update File: secret"),
		"header not first":     patchOf("secret", "*** Add File: secret"),
		"first header bad":     patchOf("*** Add File:secret", "+*** Add File: secret", "*** Add File: secret"),
		"header indented":      patchOf(" *** Add File: secret"),
		"no path":              patchOf("*** Add File: ", "+secret"),
		"blank path":           patchOf("*** Add File:    ", "+secret"),
		"padded path":          patchOf("*** Add File:  secret "),
		"control character":    patchOf("*** Add File: secret\x1b[31m"),
		"nul":                  patchOf("*** Add File: a\x00secret"),
		"lone carriage return": patchOf("*** Add File: a\rsecret"),
		"line separator":       patchOf("*** Add File: a\u2028secret"),
		"bidi override":        patchOf("*** Add File: a\u202esecret"),
		"invalid utf-8":        patchOf("*** Add File: secret\xff"),
		"glued header":         patchOf("*** Add File: a*** Update File: secret"),
		"directory":            patchOf("*** Add File: secret/"),
		"dot dot":              patchOf("*** Add File: secret/.."),
		"very long":            patchOf("*** Add File: " + strings.Repeat("secret/", 1000) + "a"),
		"argv":                 []string{"apply_patch", patchOf("*** Add File: secret")},
		"not a string":         42,
	} {
		t.Run(name, func(t *testing.T) {
			in := toolUse(t, "apply_patch", "/work/repo", patch)
			assert.Empty(t, in.File)
			assert.Empty(t, in.Program)
		})
	}
}

func TestPatchFileFollowsThePrivacySettings(t *testing.T) {
	for mode, want := range map[string]any{"name": "a.go", "relative": "pkg/a.go", "none": nil, "full": "full"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			h.config(m{"file": mode})
			h.write("repo/.git/HEAD", "ref: refs/heads/main\n", 0o600)
			cwd := filepath.Join(h.home, "repo")
			if mode == "full" {
				want = filepath.Join(cwd, "pkg", "a.go")
			}
			h.hook("PreToolUse", m{"cwd": cwd, "tool_name": "apply_patch",
				"tool_input": m{"command": patchOf("*** Add File: pkg/a.go", "+topsecret")}})
			events := h.api.eventsOf("codex-tool-use")
			require.Len(t, events, 1)
			assert.Equal(t, want, events[0]["file"])
			assert.NotContains(t, strings.Join(h.api.raw, "\n")+h.files(), "topsecret")
		})
	}
}

// apply_patch run through the shell tool is a command like any other: the name
// of its program, never a line of the patch.
func TestPatchThroughTheShell(t *testing.T) {
	patch := patchOf("*** Add File: secretfile", "+secretline")
	heredoc := "apply_patch <<'EOF'\n" + patch + "EOF\n"
	for name, tc := range map[string]struct {
		command any
		want    string
	}{
		"heredoc":              {heredoc, "apply_patch"},
		"bash -lc":             {[]string{"bash", "-lc", heredoc}, "apply_patch"},
		"bash -lc quoted":      {"bash -lc \"" + heredoc + "\"", "apply_patch"},
		"quote in the patch":   {"bash -lc 'apply_patch <<EOF\n+it's secretline\nEOF'", "apply_patch"},
		"argv":                 {[]string{"apply_patch", patch}, "apply_patch"},
		"heredoc first":        {"<<'EOF' apply_patch\n" + patch + "EOF\n", ""},
		"piped":                {"cat <<EOF | apply_patch\n" + patch + "EOF\n", "cat"},
		"the bare patch":       {patch, ""},
		"shell reading it all": {"bash <<'EOF'\n" + heredoc + "EOF\n", "bash"},
	} {
		t.Run(name, func(t *testing.T) {
			in := toolUse(t, "Bash", "/work/repo", tc.command)
			assert.Equal(t, tc.want, in.Program)
			assert.Empty(t, in.File)
		})
	}
}
