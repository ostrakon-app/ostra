package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
)

func TestConfig_Defaults(t *testing.T) {
	cfg := config.New()
	assert.Equal(t, "https://ostrakon.dev/api/v1", cfg.Endpoint)
	assert.Equal(t, "", cfg.Output)
	assert.Equal(t, "", cfg.APIKey)
}

func TestConfig_SaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	cfg := config.New()
	cfg.Endpoint = "https://example.com/api/v1"
	cfg.Output = "json"

	err := cfg.SaveTo(path)
	require.NoError(t, err)

	loaded, err := config.LoadFrom(path)
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/api/v1", loaded.Endpoint)
	assert.Equal(t, "json", loaded.Output)
}

func TestConfig_LoadMissing(t *testing.T) {
	cfg, err := config.LoadFrom("/nonexistent/config.yaml")
	require.NoError(t, err, "missing file should return defaults, not error")
	assert.Equal(t, "https://ostrakon.dev/api/v1", cfg.Endpoint)
}

func TestConfig_EnvOverride(t *testing.T) {
	t.Setenv("OSTRA_ENDPOINT", "https://env.example.com/api/v1")
	t.Setenv("OSTRA_OUTPUT", "csv")

	cfg := config.New()
	cfg.ApplyEnv()
	assert.Equal(t, "https://env.example.com/api/v1", cfg.Endpoint)
	assert.Equal(t, "csv", cfg.Output)
}

func TestConfig_SetGet(t *testing.T) {
	cfg := config.New()

	err := cfg.Set("endpoint", "https://set.example.com/api/v1")
	require.NoError(t, err)
	val, err := cfg.Get("endpoint")
	require.NoError(t, err)
	assert.Equal(t, "https://set.example.com/api/v1", val)

	_, err = cfg.Get("nonexistent")
	assert.Error(t, err)
}

func TestConfig_List(t *testing.T) {
	cfg := config.New()
	entries := cfg.List()
	assert.Contains(t, entries, config.Entry{Key: "endpoint", Value: "https://ostrakon.dev/api/v1"})
}

func TestConfig_SaveIs0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("endpoint: x\n"), 0644))
	require.NoError(t, config.New().SaveTo(path))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
}

func TestConfig_AliasesSetUnsetRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	const id = "7c9e6679-7425-40de-944b-e07fc1f90ae7"

	cfg := config.New()
	require.NoError(t, cfg.Set("alias.pc-hit", id))
	require.Error(t, cfg.Set("alias.bad", "not-a-uuid"))
	require.Error(t, cfg.Set("alias."+id, id))
	require.NoError(t, cfg.SaveTo(path))

	loaded, err := config.LoadFrom(path)
	require.NoError(t, err)
	got, err := loaded.Get("alias.pc-hit")
	require.NoError(t, err)
	assert.Equal(t, id, got)
	assert.Contains(t, loaded.List(), config.Entry{Key: "alias.pc-hit", Value: id})

	require.NoError(t, loaded.Unset("alias.pc-hit"))
	assert.Error(t, loaded.Unset("alias.pc-hit"))
}

func TestConfig_TimeoutsFromFileAndEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("timeout: 2s\nconnect_timeout: 0s\n"), 0600))
	cfg, err := config.LoadFrom(path)
	require.NoError(t, err)
	assert.Equal(t, 2*time.Second, cfg.Timeout)
	assert.Zero(t, cfg.ConnectTimeout)

	t.Setenv("OSTRA_TIMEOUT", "750ms")
	require.NoError(t, cfg.ApplyEnv())
	assert.Equal(t, 750*time.Millisecond, cfg.Timeout)

	t.Setenv("OSTRA_TIMEOUT", "soon")
	assert.Error(t, cfg.ApplyEnv())
}
