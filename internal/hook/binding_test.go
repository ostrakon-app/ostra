package hook

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestServerID(t *testing.T) {
	for _, u := range []string{
		"https://ostrakon.example", "https://ostrakon.example/", "https://ostrakon.example/api/v1",
		"https://ostrakon.example/api/v1/", "HTTPS://Ostrakon.Example:443/api/v1", "ostrakon.example",
		"https://someone@ostrakon.example",
	} {
		assert.Equal(t, "https://ostrakon.example", serverID(u), u)
	}
	assert.Equal(t, "http://[::1]:8080/o", serverID("http://[::1]:8080/o/api/v1"))
	assert.Equal(t, "http://h", serverID("http://h:80"))
	assert.Empty(t, serverID(""))
	for _, other := range []string{
		"http://ostrakon.example", "https://ostrakon.example:8443", "https://ostrakon.example/other",
		"https://ostrakon.example.evil", "https://other.example",
	} {
		assert.NotEqual(t, serverID("https://ostrakon.example"), serverID(other), other)
	}
}
