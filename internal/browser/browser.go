// Package browser opens a URL in the user's default browser, without a shell.
package browser

import (
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
)

// Open starts the platform opener for rawURL and returns without waiting for
// the browser. Only http and https URLs are accepted. The URL is passed as a
// single argument to the opener, never through a shell.
func Open(rawURL string) error {
	name, args, err := command(runtime.GOOS, rawURL)
	if err != nil {
		return err
	}
	c := exec.Command(name, args...)
	if err := c.Start(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	go func() { _ = c.Wait() }()
	return nil
}

// command returns the opener and its arguments for goos.
func command(goos, rawURL string) (string, []string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", nil, fmt.Errorf("refusing to open %q: not an http(s) URL", rawURL)
	}
	switch goos {
	case "darwin":
		return "open", []string{rawURL}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", rawURL}, nil
	default:
		return "xdg-open", []string{rawURL}, nil
	}
}
