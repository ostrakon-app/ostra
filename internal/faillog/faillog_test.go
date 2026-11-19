package faillog_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hoka/becounted/internal/cli/faillog"
)

func TestAppend_CapsLinesKeepsNewest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "failed.log")
	for i := 0; i < 5; i++ {
		require.NoError(t, faillog.Append(path, 3, "t", "err"+string(rune('a'+i))))
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 3)
	assert.Contains(t, lines[0], "errc")
	assert.Contains(t, lines[2], "erre")

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
}

func TestAppend_FlattensNewlines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "failed.log")
	require.NoError(t, faillog.Append(path, 10, "t", "a\nb"))
	data, _ := os.ReadFile(path)
	assert.Equal(t, 1, strings.Count(string(data), "\n"))
}

func TestDefaultPath_XDG(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/x/state")
	assert.Equal(t, "/x/state/bctl/failed.log", faillog.DefaultPath())
}
