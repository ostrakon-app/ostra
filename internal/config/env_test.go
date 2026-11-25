package config

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := warnOut
	warnOut = &buf
	warned = map[string]bool{}
	t.Cleanup(func() { warnOut = prev; warned = map[string]bool{} })
	return &buf
}

func TestLookupEnv_Precedence(t *testing.T) {
	tests := []struct {
		name       string
		ostra      string
		legacy     string
		want       string
		wantOK     bool
		wantNotice bool
	}{
		{"neither", "", "", "", false, false},
		{"new only", "new", "", "new", true, false},
		{"legacy only", "", "old", "old", true, true},
		{"both, new wins", "new", "old", "new", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := captureWarnings(t)
			t.Setenv("OSTRA_API_KEY", tt.ostra)
			t.Setenv("BCTL_API_KEY", tt.legacy)

			got, ok := LookupEnv("API_KEY")
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
			if tt.wantNotice {
				assert.Contains(t, buf.String(), "BCTL_API_KEY is deprecated, rename it to OSTRA_API_KEY")
			} else {
				assert.Empty(t, buf.String())
			}
		})
	}
}

func TestLookupEnv_WarnsOncePerVariable(t *testing.T) {
	buf := captureWarnings(t)
	t.Setenv("OSTRA_TIMEOUT", "")
	t.Setenv("BCTL_TIMEOUT", "1s")

	Getenv("TIMEOUT")
	Getenv("TIMEOUT")
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte("deprecated")))
}

func TestApplyEnv_LegacyFallback(t *testing.T) {
	captureWarnings(t)
	t.Setenv("OSTRA_ENDPOINT", "https://new.example/api/v1")
	t.Setenv("BCTL_ENDPOINT", "https://old.example/api/v1")
	t.Setenv("OSTRA_OUTPUT", "")
	t.Setenv("BCTL_OUTPUT", "csv")

	c := New()
	assert.NoError(t, c.ApplyEnv())
	assert.Equal(t, "https://new.example/api/v1", c.Endpoint)
	assert.Equal(t, "csv", c.Output)
}
