package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func genDocsTo(t *testing.T) (string, int) {
	t.Helper()
	noEndpointEnv(t)
	dir := filepath.Join(t.TempDir(), "out")
	var code int
	captureStderr(t, func() { code = run([]string{"docs", "--dir", dir}) })
	return dir, code
}

func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	files := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		require.NoError(t, err)
		files[e.Name()] = string(b)
	}
	return files
}

func TestDocs_WorksWithoutEndpointOrConfig(t *testing.T) {
	dir, code := genDocsTo(t)
	assert.Equal(t, 0, code)
	assert.NotEmpty(t, readTree(t, dir))
}

func TestDocs_Deterministic(t *testing.T) {
	a, code := genDocsTo(t)
	require.Equal(t, 0, code)
	b, code := genDocsTo(t)
	require.Equal(t, 0, code)
	assert.Equal(t, readTree(t, a), readTree(t, b))
}

func TestDocs_OnePagePerVisibleCommand(t *testing.T) {
	dir, code := genDocsTo(t)
	require.Equal(t, 0, code)
	files := readTree(t, dir)

	want := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "help" || sub.Name() == "completion" {
				continue
			}
			walk(sub)
		}
		want[strings.ReplaceAll(c.CommandPath(), " ", "_")+".md"] = true
	}
	walk(rootCmd)

	require.Contains(t, want, "ostra_events_send.md")
	for name := range want {
		assert.Contains(t, files, name)
	}
	for name := range files {
		assert.True(t, want[name], "unexpected page %s", name)
	}
	for _, hidden := range []string{"ostra_docs.md", "ostra_completion.md", "ostra_help.md"} {
		assert.NotContains(t, files, hidden)
	}
	for name, body := range files {
		assert.NotContains(t, body, "ostra_docs.md", name)
		assert.NotContains(t, body, "ostra_completion", name)
	}
}

func TestDocs_FrontmatterAndLinks(t *testing.T) {
	dir, code := genDocsTo(t)
	require.Equal(t, 0, code)
	page := readTree(t, dir)["ostra_events_send.md"]

	assert.True(t, strings.HasPrefix(page, "---\ntitle: \"ostra events send\"\ndescription: "))
	assert.Contains(t, page, "(ostra_events.md)")
	assert.NotContains(t, page, "Auto generated")
}

func TestDocs_GlobalFlagsOnEveryPageWithoutEnvValues(t *testing.T) {
	home := t.TempDir()
	noEndpointEnv(t)
	t.Setenv("HOME", home)
	t.Setenv("OSTRA_ENDPOINT", "https://env-leak.invalid/api/v1")
	t.Setenv("OSTRA_TIMEOUT", "77s")
	dir := filepath.Join(t.TempDir(), "out")
	require.Equal(t, 0, run([]string{"docs", "--dir", dir}))

	for name, body := range readTree(t, dir) {
		if name == "ostra.md" {
			assert.Contains(t, body, "--endpoint string")
		} else {
			assert.Contains(t, body, "Options inherited from parent commands", name)
		}
		for _, flag := range []string{"--endpoint", "--output", "--api-key", "--quiet", "--timeout"} {
			assert.Contains(t, body, flag, name)
		}
		assert.NotContains(t, body, home, name)
		assert.NotContains(t, body, "env-leak", name)
		assert.NotContains(t, body, "77s", name)
	}
}

func TestDocs_RequiresDir(t *testing.T) {
	noEndpointEnv(t)
	resetFlagSet(docsCmd)
	cwd := t.TempDir()
	t.Chdir(cwd)

	var code int
	out := captureStderr(t, func() { code = run([]string{"docs"}) })

	assert.NotEqual(t, 0, code)
	assert.Contains(t, out, "--dir is required")
	assert.NotContains(t, out, "no_endpoint")
	entries, err := os.ReadDir(cwd)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestDocs_HiddenFromHelp(t *testing.T) {
	noEndpointEnv(t)
	out := captureStdout(t, func() { run([]string{"--help"}) })
	require.Contains(t, out, "triggers")
	assert.NotContains(t, out, "docs")
}

func TestNeedsEndpoint_Docs(t *testing.T) {
	assert.False(t, needsEndpoint(docsCmd))
}
