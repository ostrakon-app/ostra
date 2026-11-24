package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"
)

const (
	// DefaultEndpoint is the hosted Ostrakon API.
	DefaultEndpoint = "https://ostrakon.dev/api/v1"
	// DefaultTimeout bounds a whole request.
	DefaultTimeout = 10 * time.Second
	// DefaultConnectTimeout bounds the TCP dial and TLS handshake.
	DefaultConnectTimeout = 5 * time.Second
	// DefaultFailLogMaxLines caps the hook failure log.
	DefaultFailLogMaxLines = 200
	// DefaultMaxBodyBytes caps a hook event body before it is replaced by a stub.
	DefaultMaxBodyBytes = 4096

	aliasPrefix = "alias."
)

// Config holds ostra CLI configuration.
type Config struct {
	Endpoint        string            `yaml:"endpoint"`
	Output          string            `yaml:"output,omitempty"`
	Timeout         time.Duration     `yaml:"timeout"`
	ConnectTimeout  time.Duration     `yaml:"connect_timeout"`
	APIKeyFile      string            `yaml:"api_key_file,omitempty"`
	AliasesFile     string            `yaml:"aliases_file,omitempty"`
	FailLog         string            `yaml:"fail_log,omitempty"`
	FailLogMaxLines int               `yaml:"fail_log_max_lines"`
	MaxBodyBytes    int               `yaml:"max_body_bytes"`
	Aliases         map[string]string `yaml:"aliases,omitempty"`

	// FileAPIKey is the api_key of the config file. It is the lowest-priority
	// key source. `config set` cannot set it, but an api_key already present in
	// the file is loaded and written back unchanged on every save.
	FileAPIKey string `yaml:"api_key,omitempty"`
	// APIKey comes from the flag or env — never persisted.
	APIKey string `yaml:"-"`
}

// Entry represents a key-value config entry for listing.
type Entry struct {
	Key   string
	Value string
}

// DefaultPath returns ~/.config/ostra/config.yaml, where the config is saved.
func DefaultPath() string {
	return filepath.Join(Dir(), "config.yaml")
}

// New returns a Config with defaults.
func New() *Config {
	return &Config{
		Endpoint:        DefaultEndpoint,
		Timeout:         DefaultTimeout,
		ConnectTimeout:  DefaultConnectTimeout,
		FailLogMaxLines: DefaultFailLogMaxLines,
		MaxBodyBytes:    DefaultMaxBodyBytes,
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

// Load reads the default path, or the legacy ~/.config/ostra/config.yaml when
// that is the only one that exists (see FilePath).
func Load() (*Config, error) {
	return LoadFrom(FilePath("config.yaml"))
}

// SaveTo writes the config to a YAML file, creating parent dirs. The data goes
// to a 0600 temp file in the same directory that is renamed over path, so the
// file is never readable by others and never half written. A symlink at path is
// replaced by the regular file, not followed.
func (c *Config) SaveTo(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp") // created 0600
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write config: %w", werr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// Save writes to the default path.
func (c *Config) Save() error {
	return c.SaveTo(DefaultPath())
}

// ApplyEnv overrides config values from BCTL_* environment variables.
func (c *Config) ApplyEnv() error {
	if v := os.Getenv("BCTL_ENDPOINT"); v != "" {
		c.Endpoint = v
	}
	if v := os.Getenv("BCTL_OUTPUT"); v != "" {
		c.Output = v
	}
	if v := os.Getenv("BCTL_API_KEY"); v != "" {
		c.APIKey = v
	}
	if v := os.Getenv("BCTL_API_KEY_FILE"); v != "" {
		c.APIKeyFile = v
	}
	if v := os.Getenv("BCTL_TIMEOUT"); v != "" {
		d, err := parseDuration("BCTL_TIMEOUT", v)
		if err != nil {
			return err
		}
		c.Timeout = d
	}
	if v := os.Getenv("BCTL_CONNECT_TIMEOUT"); v != "" {
		d, err := parseDuration("BCTL_CONNECT_TIMEOUT", v)
		if err != nil {
			return err
		}
		c.ConnectTimeout = d
	}
	return nil
}

func parseDuration(key, value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid duration %q for %s — use e.g. 3s, 500ms (0 disables)", value, key)
	}
	return d, nil
}

func parseNonNegInt(key, value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid value %q for %s — use a non-negative integer", value, key)
	}
	return n, nil
}

// Set a config key by name. Aliases use the alias.<slug> form.
func (c *Config) Set(key, value string) error {
	if slug, ok := strings.CutPrefix(key, aliasPrefix); ok {
		return c.setAlias(slug, value)
	}
	switch key {
	case "endpoint":
		c.Endpoint = value
	case "output":
		c.Output = value
	case "timeout":
		d, err := parseDuration(key, value)
		if err != nil {
			return err
		}
		c.Timeout = d
	case "connect_timeout":
		d, err := parseDuration(key, value)
		if err != nil {
			return err
		}
		c.ConnectTimeout = d
	case "api_key_file":
		c.APIKeyFile = value
	case "aliases_file":
		c.AliasesFile = value
	case "fail_log":
		c.FailLog = value
	case "fail_log_max_lines":
		n, err := parseNonNegInt(key, value)
		if err != nil {
			return err
		}
		c.FailLogMaxLines = n
	case "max_body_bytes":
		n, err := parseNonNegInt(key, value)
		if err != nil {
			return err
		}
		c.MaxBodyBytes = n
	default:
		return fmt.Errorf("unknown config key: %s", key)
	}
	return nil
}

func (c *Config) setAlias(slug, value string) error {
	if slug == "" {
		return fmt.Errorf("alias slug is empty — use alias.<slug>")
	}
	if _, err := uuid.Parse(slug); err == nil {
		return fmt.Errorf("alias slug %q looks like a UUID", slug)
	}
	if _, err := uuid.Parse(value); err != nil {
		return fmt.Errorf("alias target %q is not a UUID", value)
	}
	if c.Aliases == nil {
		c.Aliases = make(map[string]string)
	}
	c.Aliases[slug] = value
	return nil
}

// Unset removes an alias, or resets any other key to its default.
func (c *Config) Unset(key string) error {
	if slug, ok := strings.CutPrefix(key, aliasPrefix); ok {
		if _, found := c.Aliases[slug]; !found {
			return fmt.Errorf("unknown alias: %s", slug)
		}
		delete(c.Aliases, slug)
		return nil
	}
	def := New()
	switch key {
	case "endpoint":
		c.Endpoint = def.Endpoint
	case "output":
		c.Output = ""
	case "timeout":
		c.Timeout = def.Timeout
	case "connect_timeout":
		c.ConnectTimeout = def.ConnectTimeout
	case "api_key_file":
		c.APIKeyFile = ""
	case "aliases_file":
		c.AliasesFile = ""
	case "fail_log":
		c.FailLog = ""
	case "fail_log_max_lines":
		c.FailLogMaxLines = def.FailLogMaxLines
	case "max_body_bytes":
		c.MaxBodyBytes = def.MaxBodyBytes
	default:
		return fmt.Errorf("unknown config key: %s", key)
	}
	return nil
}

// Get a config value by name.
func (c *Config) Get(key string) (string, error) {
	if slug, ok := strings.CutPrefix(key, aliasPrefix); ok {
		v, found := c.Aliases[slug]
		if !found {
			return "", fmt.Errorf("unknown alias: %s", slug)
		}
		return v, nil
	}
	for _, e := range c.List() {
		if e.Key == key {
			return e.Value, nil
		}
	}
	return "", fmt.Errorf("unknown config key: %s", key)
}

// List returns all config entries, aliases last (sorted by slug).
func (c *Config) List() []Entry {
	entries := []Entry{
		{Key: "endpoint", Value: c.Endpoint},
		{Key: "output", Value: c.Output},
		{Key: "timeout", Value: c.Timeout.String()},
		{Key: "connect_timeout", Value: c.ConnectTimeout.String()},
		{Key: "api_key_file", Value: c.APIKeyFile},
		{Key: "aliases_file", Value: c.AliasesFile},
		{Key: "fail_log", Value: c.FailLog},
		{Key: "fail_log_max_lines", Value: strconv.Itoa(c.FailLogMaxLines)},
		{Key: "max_body_bytes", Value: strconv.Itoa(c.MaxBodyBytes)},
	}
	slugs := make([]string, 0, len(c.Aliases))
	for s := range c.Aliases {
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)
	for _, s := range slugs {
		entries = append(entries, Entry{Key: aliasPrefix + s, Value: c.Aliases[s]})
	}
	return entries
}
