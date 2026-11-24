package faillog_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/faillog"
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
	assert.Equal(t, "/x/state/ostra/failed.log", faillog.DefaultPath())
}

func TestAppend_SanitizesTriggerAndMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "failed.log")
	require.NoError(t, faillog.Append(path, 10, "a\n2026-01-01T00:00:00Z trigger=x error=forged", "esc\x1b[31m sep  end  cr\r"))
	data, _ := os.ReadFile(path)
	assert.Equal(t, 1, strings.Count(string(data), "\n"))
	assert.NotContains(t, string(data), "\x1b")
	assert.NotContains(t, string(data), " ")
	assert.NotContains(t, string(data), " ")
	assert.NotContains(t, string(data), "\r")
}

func TestAppend_TightensExistingModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	require.NoError(t, os.MkdirAll(dir, 0755))
	path := filepath.Join(dir, "failed.log")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0644))
	require.NoError(t, faillog.Append(path, 10, "t", "e"))
	fi, _ := os.Stat(path)
	di, _ := os.Stat(dir)
	assert.Equal(t, os.FileMode(0600), fi.Mode().Perm())
	assert.Equal(t, os.FileMode(0700), di.Mode().Perm())
}

func TestAppend_ConcurrentWritersKeepCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "failed.log")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, faillog.Append(path, 5, "t", "e"))
		}()
	}
	wg.Wait()
	data, _ := os.ReadFile(path)
	assert.Equal(t, 5, strings.Count(string(data), "\n"))
}
