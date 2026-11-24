package client_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
)

func TestTokenStore_SaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	store := client.NewTokenStore(path)

	tokens := &client.Tokens{
		AccessToken:  "access-123",
		RefreshToken: "refresh-456",
		ExpiresIn:    900,
	}

	err := store.Save(tokens)
	require.NoError(t, err)

	loaded, err := store.Load()
	require.NoError(t, err)
	assert.Equal(t, "access-123", loaded.AccessToken)
	assert.Equal(t, "refresh-456", loaded.RefreshToken)
}

func TestTokenStore_LoadMissing(t *testing.T) {
	store := client.NewTokenStore("/nonexistent/auth.json")
	tokens, err := store.Load()
	require.NoError(t, err)
	assert.Nil(t, tokens)
}

func TestTokenStore_Clear(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	store := client.NewTokenStore(path)

	err := store.Save(&client.Tokens{AccessToken: "x"})
	require.NoError(t, err)

	err = store.Clear()
	require.NoError(t, err)

	loaded, err := store.Load()
	require.NoError(t, err)
	assert.Nil(t, loaded)
}

func TestTokens_ExpiresAt(t *testing.T) {
	saved := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	tokens := &client.Tokens{SavedAt: saved, ExpiresIn: 900}

	assert.Equal(t, saved.Add(900*time.Second), tokens.ExpiresAt())
}

func TestTokens_ExpiresAt_Zero(t *testing.T) {
	assert.True(t, (&client.Tokens{}).ExpiresAt().IsZero())
	assert.True(t, (&client.Tokens{SavedAt: time.Now()}).ExpiresAt().IsZero())
}

func TestAuthResolver_APIKeyPriority(t *testing.T) {
	r := client.NewAuthResolver("flag-key", "", nil)
	method, header := r.Resolve()
	assert.Equal(t, "api-key", method)
	assert.Equal(t, "flag-key", header)
}

func TestAuthResolver_EnvAPIKey(t *testing.T) {
	r := client.NewAuthResolver("", "env-key", nil)
	method, header := r.Resolve()
	assert.Equal(t, "api-key", method)
	assert.Equal(t, "env-key", header)
}

func TestAuthResolver_JWT(t *testing.T) {
	tokens := &client.Tokens{AccessToken: "jwt-token", RefreshToken: "refresh"}
	r := client.NewAuthResolver("", "", tokens)
	method, header := r.Resolve()
	assert.Equal(t, "jwt", method)
	assert.Equal(t, "jwt-token", header)
}

func TestAuthResolver_None(t *testing.T) {
	r := client.NewAuthResolver("", "", nil)
	method, _ := r.Resolve()
	assert.Equal(t, "none", method)
}

func TestAuthResolver_RequireJWT(t *testing.T) {
	tests := []struct {
		name     string
		resolver *client.AuthResolver
		wantErr  bool
	}{
		{"flag api key rejected", client.NewAuthResolver("sk_flag", "", nil), true},
		{"env api key rejected", client.NewAuthResolver("", "sk_env", nil), true},
		{"jwt allowed", client.NewAuthResolver("", "", &client.Tokens{AccessToken: "jwt"}), false},
		{"no auth allowed", client.NewAuthResolver("", "", nil), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.resolver.RequireJWT()
			if tt.wantErr {
				assert.ErrorIs(t, err, client.ErrJWTAuthRequired)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestAuthResolver_NeedsRefresh(t *testing.T) {
	expired := &client.Tokens{AccessToken: "a", RefreshToken: "r", ExpiresIn: 900, SavedAt: time.Now().Add(-2 * time.Hour)}
	valid := &client.Tokens{AccessToken: "a", RefreshToken: "r", ExpiresIn: 900, SavedAt: time.Now()}
	noRefresh := &client.Tokens{AccessToken: "a", ExpiresIn: 900, SavedAt: time.Now().Add(-2 * time.Hour)}

	tests := []struct {
		name     string
		resolver *client.AuthResolver
		want     bool
	}{
		{"flag api key wins over expired jwt", client.NewAuthResolver("flag-key", "", expired), false},
		{"env api key wins over expired jwt", client.NewAuthResolver("", "env-key", expired), false},
		{"expired jwt", client.NewAuthResolver("", "", expired), true},
		{"valid jwt", client.NewAuthResolver("", "", valid), false},
		{"expired jwt without refresh token", client.NewAuthResolver("", "", noRefresh), false},
		{"no tokens", client.NewAuthResolver("", "", nil), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.resolver.NeedsRefresh())
		})
	}
}
