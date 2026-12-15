// Package ssologin holds the client side of the ostra SSO logins: PKCE, the
// loopback listener of RFC 8252 and the device grant polling.
package ssologin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NewVerifier returns a PKCE code verifier: 32 random bytes, base64url (43 chars).
func NewVerifier() (string, error) { return randomString(32) }

// NewState returns an unguessable state value: 32 random bytes, base64url.
func NewState() (string, error) { return randomString(32) }

// Challenge returns the S256 code challenge of verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
