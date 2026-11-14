package config_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hoka/becounted/internal/cli/config"
)

func TestConfig_Defaults(t *testing.T) {
	cfg := config.New()
	assert.Equal(t, "http://localhost:3000/api/v1", cfg.Endpoint)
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
	assert.Equal(t, "http://localhost:3000/api/v1", cfg.Endpoint)
}

func TestConfig_EnvOverride(t *testing.T) {
	t.Setenv("BCTL_ENDPOINT", "https://env.example.com/api/v1")
	t.Setenv("BCTL_OUTPUT", "csv")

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
	assert.Contains(t, entries, config.Entry{Key: "endpoint", Value: "http://localhost:3000/api/v1"})
}
