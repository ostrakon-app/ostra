package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
)

// BEC-272: auth status reports the method and source the request path really
// uses, instead of only looking at OSTRA_API_KEY.
func TestAuthStatus_MethodAndSource(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(keyFile, []byte("sk_from_file\n"), 0600))

	tests := []struct {
		name       string
		args       []string
		env        map[string]string
		config     func(*config.Config)
		tokens     bool
		wantMethod string
		wantSource string
	}{
		{"flag", []string{"--api-key", "sk_flag"}, nil, nil, false, "api-key", "flag"},
		{"flag file", []string{"--api-key-file", keyFile}, nil, nil, false, "api-key", "file"},
		{"env key", nil, map[string]string{"OSTRA_API_KEY": "sk_env"}, nil, false, "api-key", "env"},
		{"env key file", nil, map[string]string{"OSTRA_API_KEY_FILE": keyFile}, nil, false, "api-key", "env"},
		{"config key file", nil, nil, func(c *config.Config) { c.APIKeyFile = keyFile }, false, "api-key", "config"},
		{"config api_key", nil, nil, func(c *config.Config) { c.FileAPIKey = "sk_config" }, false, "api-key", "config"},
		{"stored login", nil, nil, nil, true, "jwt", "login"},
		{"nothing", nil, nil, nil, false, "none", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetSendState(t)
			t.Setenv("OSTRA_API_KEY", "")
			t.Setenv("OSTRA_API_KEY_FILE", "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"6f9619ff-8b86-d011-b42d-00c04fc964ff","plan":"free","limits":{"rpm":60,"max_triggers":5,"retention":"7d"}}`))
			}))
			t.Cleanup(srv.Close)
			t.Setenv("OSTRA_ENDPOINT", srv.URL)

			if tt.config != nil {
				saveConfig(t, tt.config)
			}
			if tt.tokens {
				require.NoError(t, client.NewTokenStore(client.DefaultTokenPath()).Save(&client.Tokens{AccessToken: "jwt", ExpiresIn: 900}))
			}

			rootCmd.SetArgs(append([]string{"auth", "status", "-o", "json"}, tt.args...))
			var err error
			out := captureStdout(t, func() { err = rootCmd.Execute() })
			require.NoError(t, err)

			var env struct {
				Data map[string]any `json:"data"`
			}
			require.NoError(t, json.Unmarshal([]byte(out), &env))
			got := env.Data
			assert.Equal(t, tt.wantMethod, got["method"])
			assert.Equal(t, tt.wantSource, got["source"])
			assert.Equal(t, "6f9619ff-8b86-d011-b42d-00c04fc964ff", got["account_id"])
		})
	}
}
