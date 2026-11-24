package config_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func captureNotice(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := config.Notice
	config.Notice = &buf
	t.Cleanup(func() { config.Notice = prev })
	return &buf
}

func TestFilePathPrefersOstraDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	notice := captureNotice(t)
	writeFile(t, filepath.Join(home, ".config", "ostra", "config.yaml"), "endpoint: https://new.example/api/v1\n")
	writeFile(t, filepath.Join(home, ".config", "bctl", "config.yaml"), "endpoint: https://old.example/api/v1\n")

	cfg, err := config.Load()
	require.NoError(t, err)

	assert.Equal(t, "https://new.example/api/v1", cfg.Endpoint)
	assert.Empty(t, notice.String())
}

func TestFilePathFallsBackToBctlDirWithMigrationMessage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	notice := captureNotice(t)
	legacy := filepath.Join(home, ".config", "bctl", "config.yaml")
	writeFile(t, legacy, "endpoint: https://old.example/api/v1\n")

	cfg, err := config.Load()
	require.NoError(t, err)

	assert.Equal(t, "https://old.example/api/v1", cfg.Endpoint)
	assert.Contains(t, notice.String(), legacy)
	assert.Contains(t, notice.String(), "mv ")
	assert.Contains(t, notice.String(), filepath.Join(home, ".config", "ostra", "config.yaml"))
}

func TestSaveWritesToOstraDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	captureNotice(t)
	writeFile(t, filepath.Join(home, ".config", "bctl", "config.yaml"), "endpoint: https://old.example/api/v1\n")

	cfg, err := config.Load()
	require.NoError(t, err)
	require.NoError(t, cfg.Save())

	_, err = os.Stat(filepath.Join(home, ".config", "ostra", "config.yaml"))
	assert.NoError(t, err)
}

func TestFilePathDefaultsToOstraDirWhenNothingExists(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	notice := captureNotice(t)

	assert.Equal(t, filepath.Join(home, ".config", "ostra", "auth.json"), config.FilePath("auth.json"))
	assert.Empty(t, notice.String())
}

func TestFilePathFallsBackForAuthJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	notice := captureNotice(t)
	legacy := filepath.Join(home, ".config", "bctl", "auth.json")
	writeFile(t, legacy, "{}")

	assert.Equal(t, legacy, config.FilePath("auth.json"))
	assert.Contains(t, notice.String(), "auth.json")
}

func TestFilePathResolvesEachFileIndependently(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	captureNotice(t)
	newConfig := filepath.Join(home, ".config", "ostra", "config.yaml")
	legacyAuth := filepath.Join(home, ".config", "bctl", "auth.json")
	writeFile(t, newConfig, "endpoint: https://new.example/api/v1\n")
	writeFile(t, legacyAuth, "{}")

	assert.Equal(t, newConfig, config.FilePath("config.yaml"))
	assert.Equal(t, legacyAuth, config.FilePath("auth.json"))
}
