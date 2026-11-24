package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
)

// ErrJWTAuthRequired is returned when an operation requires JWT auth but the
// resolved auth method is an API key. JWT-only endpoints reject API keys
// server-side; the CLI fails locally instead of sending a doomed 403 request.
var ErrJWTAuthRequired = errors.New("this command requires JWT auth — run ostra login (API keys cannot manage API keys)")

// Tokens holds stored authentication tokens.
type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresIn    int64     `json:"expires_in"`
	SavedAt      time.Time `json:"saved_at"`
}

// expirySkew refreshes the access token slightly before the server rejects it,
// absorbing clock drift between the client and the server.
const expirySkew = 30 * time.Second

// IsExpired checks if the access token has expired, minus a clock skew margin.
func (t *Tokens) IsExpired() bool {
	return time.Since(t.SavedAt) > time.Duration(t.ExpiresIn)*time.Second-expirySkew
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

// DefaultTokenPath returns ~/.config/ostra/auth.json, or the legacy
// ~/.config/bctl/auth.json when that is the only one that exists.
func DefaultTokenPath() string {
	return config.FilePath("auth.json")
}

// NewTokenStore creates a token store at the given path.
func NewTokenStore(path string) *TokenStore {
	return &TokenStore{path: path}
}

// Save writes tokens to disk with 0600 permissions. The file is written to a
// temporary sibling and renamed into place so a crash never leaves a
// half-written auth.json.
func (s *TokenStore) Save(tokens *Tokens) error {
	tokens.SavedAt = time.Now()
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create auth dir: %w", err)
	}
	data, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal tokens: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".auth-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp auth file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(tmpName)
	}()

	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("write temp auth file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp auth file: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("replace auth file: %w", err)
	}
	return nil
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

// RequireJWT returns ErrJWTAuthRequired when the resolver would authenticate
// with an API key. Commands targeting JWT-only server routes use it to fail
// locally before sending a request.
func (r *AuthResolver) RequireJWT() error {
	method, _ := r.Resolve()
	if method == "api-key" {
		return ErrJWTAuthRequired
	}
	return nil
}

// NeedsRefresh reports whether the resolver would use an expired JWT access
// token that can be replaced by a stored refresh token. API key auth never
// needs refreshing.
func (r *AuthResolver) NeedsRefresh() bool {
	if r.flagAPIKey != "" || r.envAPIKey != "" {
		return false
	}
	return r.tokens != nil &&
		r.tokens.AccessToken != "" &&
		r.tokens.RefreshToken != "" &&
		r.tokens.IsExpired()
}

// RefreshToken returns the stored refresh token, or "" when unavailable.
func (r *AuthResolver) RefreshToken() string {
	if r.tokens == nil {
		return ""
	}
	return r.tokens.RefreshToken
}

// UpdateTokens replaces the stored tokens after a successful refresh.
func (r *AuthResolver) UpdateTokens(tokens *Tokens) {
	r.tokens = tokens
}
