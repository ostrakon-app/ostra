package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLookupEnv(t *testing.T) {
	tests := []struct {
		name   string
		value  string
		want   string
		wantOK bool
	}{
		{"unset or empty", "", "", false},
		{"set", "new", "new", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OSTRA_API_KEY", tt.value)

			got, ok := LookupEnv("API_KEY")
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestLookupEnv_IgnoresOtherPrefixes(t *testing.T) {
	t.Setenv("OSTRA_API_KEY", "")
	t.Setenv("OTHER_API_KEY", "other")
	t.Setenv("API_KEY", "bare")

	got, ok := LookupEnv("API_KEY")
	assert.Empty(t, got)
	assert.False(t, ok)
}

func TestApplyEnv(t *testing.T) {
	t.Setenv("OSTRA_ENDPOINT", "https://new.example/api/v1")
	t.Setenv("OSTRA_OUTPUT", "")
	t.Setenv("OTHER_OUTPUT", "csv")

	c := New()
	assert.NoError(t, c.ApplyEnv())
	assert.Equal(t, "https://new.example/api/v1", c.Endpoint)
	assert.NotEqual(t, "csv", c.Output)
}
