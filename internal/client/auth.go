package client

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Tokens holds stored authentication tokens.
type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresIn    int64     `json:"expires_in"`
	SavedAt      time.Time `json:"saved_at"`
}

// IsExpired checks if the access token has expired.
func (t *Tokens) IsExpired() bool {
	return time.Since(t.SavedAt).Seconds() > float64(t.ExpiresIn)
}

// ExpiresAt returns the timestamp at which the access token expires.
// It is the zero time when the token has no stored expiry.
func (t *Tokens) ExpiresAt() time.Time {
	if t.SavedAt.IsZero() || t.ExpiresIn <= 0 {
		return time.Time{}
	}
	return t.SavedAt.Add(time.Duration(t.ExpiresIn) * time.Second)
}

// TokenStore manages auth.json persistence.
type TokenStore struct {
	path string
}

// DefaultTokenPath returns ~/.config/bctl/auth.json.
func DefaultTokenPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "bctl", "auth.json")
}

// NewTokenStore creates a token store at the given path.
func NewTokenStore(path string) *TokenStore {
	return &TokenStore{path: path}
}

// Save writes tokens to disk with 0600 permissions.
func (s *TokenStore) Save(tokens *Tokens) error {
	tokens.SavedAt = time.Now()
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return fmt.Errorf("create auth dir: %w", err)
	}
	data, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal tokens: %w", err)
	}
	return os.WriteFile(s.path, data, 0600)
}

// Load reads tokens from disk. Returns nil, nil if file is missing.
func (s *TokenStore) Load() (*Tokens, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read auth file: %w", err)
	}
	var tokens Tokens
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, fmt.Errorf("parse auth file: %w", err)
	}
	return &tokens, nil
}

// Clear removes the auth file.
func (s *TokenStore) Clear() error {
	err := os.Remove(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// AuthResolver determines which auth method to use.
type AuthResolver struct {
	flagAPIKey string
	envAPIKey  string
	tokens     *Tokens
}

// NewAuthResolver creates an auth resolver with the given sources.
func NewAuthResolver(flagAPIKey, envAPIKey string, tokens *Tokens) *AuthResolver {
	return &AuthResolver{
		flagAPIKey: flagAPIKey,
		envAPIKey:  envAPIKey,
		tokens:     tokens,
	}
}

// Resolve returns (method, headerValue). Method is "api-key", "jwt", or "none".
func (r *AuthResolver) Resolve() (string, string) {
	if r.flagAPIKey != "" {
		return "api-key", r.flagAPIKey
	}
	if r.envAPIKey != "" {
		return "api-key", r.envAPIKey
	}
	if r.tokens != nil && r.tokens.AccessToken != "" {
		return "jwt", r.tokens.AccessToken
	}
	return "none", ""
}
