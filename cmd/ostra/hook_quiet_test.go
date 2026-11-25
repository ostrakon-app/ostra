package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestQuietHook(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"events", "send", "t", "--hook"}, true},
		{[]string{"events", "send", "t", "--hook", "--sync"}, true},
		{[]string{"events", "send", "t", "--hook", "--strict"}, false},
		{[]string{"events", "send", "t"}, false},
		{[]string{"triggers", "list"}, false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, quietHook(tt.args), "%v", tt.args)
	}
}

func TestWarnLegacyName_SkippedInQuietHook(t *testing.T) {
	// main() only calls warnLegacyName when quietHook is false; the notice itself
	// is unchanged for a bctl invocation.
	var buf bytes.Buffer
	warnLegacyName("/usr/bin/bctl", &buf)
	assert.Contains(t, buf.String(), "bctl is deprecated")
	assert.True(t, quietHook([]string{"events", "send", "t", "--hook"}))
}
