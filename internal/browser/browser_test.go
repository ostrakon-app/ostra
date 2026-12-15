package browser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCommand(t *testing.T) {
	const u = "https://example.com/a?b=1&c=2"
	for goos, want := range map[string]string{"linux": "xdg-open", "darwin": "open", "windows": "rundll32", "freebsd": "xdg-open"} {
		name, args, err := command(goos, u)
		require.NoError(t, err)
		assert.Equal(t, want, name)
		assert.Equal(t, u, args[len(args)-1], "the URL is one untouched argument")
	}
}

func TestCommand_RefusesNonHTTP(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "javascript:alert(1)", "ms-msdt:foo", "", "http://", "-flag"} {
		_, _, err := command("linux", u)
		assert.Error(t, err, u)
	}
}
