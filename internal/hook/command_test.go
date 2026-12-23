package hook

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLeadingRedirection(t *testing.T) {
	for command, want := range map[string]string{
		"2>/tmp/x git push":            "git",
		"2> /tmp/x git push":           "git",
		">out make":                    "make",
		"&>out make":                   "make",
		"&>>out make":                  "make",
		"<in sort":                     "sort",
		"2>&1 make":                    "make",
		">>'a b' 2>&1 FOO=1 make all":  "make",
		">| out make":                  "make",
		"A=1>out make":                 "make",
		"bash 2>&1 -c ls":              "bash",
		"bash -c 2>&1 ls":              "bash",
		`bash -lc "2>/tmp/x git push"`: "git",
		">$(secret) make":              "",
		">(secret) make":               "",
		"<<EOF cat\nsecret\nEOF":       "",
		"<<<secret cat":                "",
		">! secret make":               "",
		"2>":                           "",
		">":                            "",
		">\nsecret":                    "",
		"2>/tmp/x":                     "",
		"2 >x":                         "2",
		"git status 2>&1":              "git",
	} {
		raw, err := json.Marshal(command)
		require.NoError(t, err)
		assert.Equal(t, want, programName(raw), "%q", command)
	}
}
