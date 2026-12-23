package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ostrakon-app/ostra/internal/config"
)

// A hook key is bound to the server it was made for: api_url of hooks.json
// names it, and so does the name of the key files setup writes.

// serverID tells servers apart: two spellings of one API URL give the same id.
func serverID(u string) string {
	base := apiBase(strings.TrimSpace(u))
	p, err := url.Parse(base)
	if err != nil || p.Host == "" {
		return base
	}
	host, port := strings.ToLower(p.Hostname()), p.Port()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" && !(p.Scheme == "http" && port == "80") && !(p.Scheme == "https" && port == "443") {
		host += ":" + port
	}
	path := strings.TrimSuffix(strings.TrimRight(p.Path, "/"), "/api/v1")
	return p.Scheme + "://" + host + strings.TrimRight(path, "/")
}

// ownKeyFile is where setup writes the key of an agent for a server. One file
// per server, so that changing hooks.json changes URL and key at once.
func ownKeyFile(agent, endpoint string) string {
	sum := sha256.Sum256([]byte(serverID(endpoint)))
	return filepath.Join(config.Dir(), "hook-"+agent+"-"+hex.EncodeToString(sum[:4])+".key")
}

var serverSuffix = regexp.MustCompile(`^-[0-9a-f]{8}$`)

var serverKeyName = regexp.MustCompile(`^hook-.+-([0-9a-f]{8})\.key$`)

// linksToOtherServer reports whether path, named as the key file of a server, is
// a link that leads through the key file of another one.
func linksToOtherServer(path string) bool {
	own := serverKeyName.FindStringSubmatch(filepath.Base(path))
	if own == nil {
		return false
	}
	// Bounded: a loop of links gives no key anyway.
	for range 40 {
		target, err := os.Readlink(path)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
		if m := serverKeyName.FindStringSubmatch(filepath.Base(path)); m != nil && m[1] != own[1] {
			return true
		}
	}
	return false
}

// sameDir tells one directory from another, whatever links lead to it.
func sameDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}

// sameKeyFile reports whether two paths name the same file of a directory.
func sameKeyFile(a, b string) bool {
	return filepath.Base(a) == filepath.Base(b) && sameDir(filepath.Dir(a), filepath.Dir(b))
}

// setupKeyFile reports whether path is a key file setup writes: one of a server,
// or hook-<agent>.key.
func setupKeyFile(agent, path string) (ours, ofAServer bool) {
	if !sameDir(filepath.Dir(filepath.Clean(path)), config.Dir()) {
		return false, false
	}
	name, ok := strings.CutPrefix(filepath.Base(path), "hook-"+agent)
	if ok {
		name, ok = strings.CutSuffix(name, ".key")
	}
	ofAServer = ok && serverSuffix.MatchString(name)
	return ofAServer || ok && name == "", ofAServer
}
