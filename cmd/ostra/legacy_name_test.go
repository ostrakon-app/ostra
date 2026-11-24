package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWarnLegacyName(t *testing.T) {
	cases := map[string]bool{
		"bctl":                     true,
		"/usr/local/bin/bctl":      true,
		"bctl.exe":                 true,
		"ostra":                    false,
		"/home/u/.local/bin/ostra": false,
		"bctl-other":               false,
	}
	for argv0, want := range cases {
		t.Run(argv0, func(t *testing.T) {
			var buf bytes.Buffer
			warnLegacyName(argv0, &buf)
			if want {
				assert.Contains(t, buf.String(), "bctl is deprecated")
				assert.Contains(t, buf.String(), "ostra")
			} else {
				assert.Empty(t, buf.String())
			}
		})
	}
}
