package config

import (
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Config holds bctl CLI configuration.
type Config struct {
	Endpoint string `yaml:"endpoint"`
	Output   string `yaml:"output,omitempty"`
	APIKey   string `yaml:"-"` // never persisted — flag/env only
}

// Entry represents a key-value config entry for listing.
type Entry struct {
	Key   string
	Value string
}

// DefaultPath returns ~/.config/bctl/config.yaml.
func DefaultPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "bctl", "config.yaml")
}

// New returns a Config with defaults.
func New() *Config {
	return &Config{
		Endpoint: "http://localhost:3000/api/v1",
	}
}

// LoadFrom reads a YAML config file. Returns defaults if file is missing.
func LoadFrom(path string) (*Config, error) {
	cfg := New()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

// Load reads from the default path.
func Load() (*Config, error) {
	return LoadFrom(DefaultPath())
}

// SaveTo writes the config to a YAML file, creating parent dirs.
func (c *Config) SaveTo(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return os.WriteFile(path, data, 0644)
}

// Save writes to the default path.
func (c *Config) Save() error {
	return c.SaveTo(DefaultPath())
}

// ApplyEnv overrides config values from BCTL_* environment variables.
func (c *Config) ApplyEnv() {
	if v := os.Getenv("BCTL_ENDPOINT"); v != "" {
		c.Endpoint = v
	}
	if v := os.Getenv("BCTL_OUTPUT"); v != "" {
		c.Output = v
	}
	if v := os.Getenv("BCTL_API_KEY"); v != "" {
		c.APIKey = v
	}
}

// Set a config key by name.
func (c *Config) Set(key, value string) error {
	switch key {
	case "endpoint":
		c.Endpoint = value
	case "output":
		c.Output = value
	default:
		return fmt.Errorf("unknown config key: %s", key)
	}
	return nil
}

// Get a config value by name.
func (c *Config) Get(key string) (string, error) {
	switch key {
	case "endpoint":
		return c.Endpoint, nil
	case "output":
		return c.Output, nil
	default:
		return "", fmt.Errorf("unknown config key: %s", key)
	}
}

// List returns all config entries.
func (c *Config) List() []Entry {
	return []Entry{
		{Key: "endpoint", Value: c.Endpoint},
		{Key: "output", Value: c.Output},
	}
}
