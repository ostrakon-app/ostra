// Package update implements `ostra update`: it reads the latest release of
// ostrakon-app/ostra, and replaces the running binary with the matching archive.
//
// It talks to the releases only, over a plain http.Client that never carries
// credentials. The layout is the one of GitHub releases, which install.sh reads:
//
//	<base>/latest/download/VERSION
//	<base>/download/<version>/ostra_<version>_<os>_<arch>.tar.gz
//	<base>/download/<version>/SHA256SUMS
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostrakon-app/ostra/internal/client"
)

// DefaultBaseURL is the root of the GitHub releases, the same default as install.sh.
const DefaultBaseURL = "https://github.com/ostrakon-app/ostra/releases"

// Size caps: a body larger than its cap is an error, never read unbounded.
const (
	maxVersionBytes  = 256
	maxSumsBytes     = 64 << 10
	maxArchiveBytes  = 200 << 20
	maxBinaryBytes   = 200 << 20
	maxVersionLength = 64
	// minArchiveTimeout keeps the default 10s --timeout from cutting the
	// download of the archive on a slow link.
	minArchiveTimeout = 2 * time.Minute
)

var (
	// ErrNotWritable means the directory of the binary refuses a new file.
	ErrNotWritable = errors.New("binary directory is not writable")
	// ErrUnsupported means there is no release for this OS or architecture.
	ErrUnsupported = errors.New("unsupported platform")

	versionChars = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	releaseRe    = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)
	sha256Re     = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// ValidVersion applies the install.sh rules: at most 64 characters from
// [A-Za-z0-9._-], starting with v and a digit. It guards every use of a remote
// version in a URL or a file name.
func ValidVersion(v string) bool {
	if len(v) > maxVersionLength || !versionChars.MatchString(v) {
		return false
	}
	return len(v) >= 2 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9'
}

// Release is a parsed vMAJOR.MINOR.PATCH.
type Release [3]int

// ParseRelease parses exactly vMAJOR.MINOR.PATCH. Anything else (dev, empty,
// git describe output, pseudo-versions, pre-releases) is not a release.
func ParseRelease(v string) (Release, bool) {
	m := releaseRe.FindStringSubmatch(v)
	if m == nil {
		return Release{}, false
	}
	var r Release
	for i := range r {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return Release{}, false
		}
		r[i] = n
	}
	return r, true
}

// IsRelease reports whether v is a tagged release build.
func IsRelease(v string) bool {
	_, ok := ParseRelease(v)
	return ok
}

// Compare returns -1, 0 or 1, comparing numerically (v0.10.0 > v0.9.0).
func Compare(a, b Release) int {
	for i := range a {
		switch {
		case a[i] < b[i]:
			return -1
		case a[i] > b[i]:
			return 1
		}
	}
	return 0
}

// ValidBaseURL checks an override of the downloads root.
func ValidBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid base URL %q: expected http(s)://host/path", raw)
	}
	return nil
}

// Updater fetches releases.
type Updater struct {
	BaseURL string
	GOOS    string
	GOARCH  string
	// Timeout bounds each small request (0 disables). The archive gets at
	// least two minutes.
	Timeout time.Duration
	HTTP    *http.Client
}

// NewHTTPClient returns a client for the releases: no credentials, no
// cookies, only the dial and TLS handshake bounded by connect (0 disables).
func NewHTTPClient(connect time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: connect, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = connect
	// The archive is hashed as served: never let the transport decode it.
	tr.DisableCompression = true
	return &http.Client{Transport: tr}
}

// New builds an Updater. base may carry a trailing slash.
func New(base, goos, goarch string, timeout, connect time.Duration) *Updater {
	return &Updater{
		BaseURL: strings.TrimRight(base, "/"),
		GOOS:    goos,
		GOARCH:  goarch,
		Timeout: timeout,
		HTTP:    NewHTTPClient(connect),
	}
}

// Latest returns the version of the latest release, validated.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	body, err := u.get(ctx, u.BaseURL+"/latest/download/VERSION", maxVersionBytes, u.Timeout)
	if err != nil {
		return "", err
	}
	v := strings.Join(strings.Fields(string(body)), "")
	if !ValidVersion(v) {
		return "", fmt.Errorf("%s/latest/download/VERSION does not hold a version", u.BaseURL)
	}
	return v, nil
}

// ArchiveName is the archive of version for this platform.
func (u *Updater) ArchiveName(version string) string {
	return fmt.Sprintf("ostra_%s_%s_%s.tar.gz", version, u.GOOS, u.GOARCH)
}

// CheckPlatform fails when no release exists for the OS and architecture.
func (u *Updater) CheckPlatform() error {
	if (u.GOOS != "linux" && u.GOOS != "darwin") || (u.GOARCH != "amd64" && u.GOARCH != "arm64") {
		return fmt.Errorf("%w: %s/%s (ostra ships for linux and darwin, amd64 and arm64)", ErrUnsupported, u.GOOS, u.GOARCH)
	}
	return nil
}

// Install downloads version, checks the archive against SHA256SUMS, and
// atomically replaces the binary at exe (a real path, symlinks resolved).
// Whatever fails, exe is left untouched and no temporary file stays behind.
func (u *Updater) Install(ctx context.Context, version, exe string) error {
	if !ValidVersion(version) {
		return fmt.Errorf("invalid version %q", version)
	}
	if err := u.CheckPlatform(); err != nil {
		return err
	}

	// Create the temp file first, next to the binary (same filesystem, so the
	// rename is atomic): an unwritable directory fails before any download.
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".ostra-update-*")
	if err != nil {
		return fmt.Errorf("%w: cannot write to %s: re-run the install script "+
			"(curl -fsSL https://raw.githubusercontent.com/ostrakon-app/ostra/main/install.sh | sh), or use sudo / your package manager: %v",
			ErrNotWritable, dir, err)
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name()) // fails harmlessly after a successful rename
	}()

	archive := u.ArchiveName(version)
	base := u.BaseURL + "/download/" + version
	sums, err := u.get(ctx, base+"/SHA256SUMS", maxSumsBytes, u.Timeout)
	if err != nil {
		return err
	}
	want, err := checksumFor(sums, archive)
	if err != nil {
		return err
	}
	data, err := u.get(ctx, base+"/"+archive, maxArchiveBytes, u.archiveTimeout())
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, want) {
		return fmt.Errorf("checksum mismatch for %s (expected %s, got %s)", archive, want, got)
	}

	if err := extractBinary(data, tmp); err != nil {
		return fmt.Errorf("extract %s: %w", archive, err)
	}
	if err := checkMagic(tmp, u.GOOS); err != nil {
		return fmt.Errorf("extract %s: %w", archive, err)
	}

	mode := os.FileMode(0o755)
	if st, err := os.Stat(exe); err == nil {
		mode = st.Mode().Perm()
	}
	if err := tmp.Chmod(mode); err != nil {
		return fmt.Errorf("chmod: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	if err := os.Rename(tmp.Name(), exe); err != nil {
		return fmt.Errorf("replace %s: %w", exe, err)
	}
	return nil
}

func (u *Updater) archiveTimeout() time.Duration {
	if u.Timeout > 0 && u.Timeout < minArchiveTimeout {
		return minArchiveTimeout
	}
	return u.Timeout
}

// get fetches rawURL and reads at most max bytes. A longer body, a status
// other than 200 and a body cut short are errors. No header beyond Go's
// defaults is sent.
func (u *Updater) get(ctx context.Context, rawURL string, max int64, timeout time.Duration) ([]byte, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", rawURL, err)
	}
	resp, err := u.HTTP.Do(req)
	if err != nil {
		return nil, wrapNet(rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, wrapNet(rawURL, err)
	}
	if int64(len(body)) > max {
		return nil, fmt.Errorf("GET %s: response larger than %d bytes", rawURL, max)
	}
	return body, nil
}

func wrapNet(rawURL string, err error) error {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return fmt.Errorf("%w: GET %s: %w", client.ErrTimeout, rawURL, err)
	}
	return fmt.Errorf("GET %s: %w", rawURL, err)
}

// checksumFor finds the hash of name in sha256sum output (`<hash>  <file>`).
func checksumFor(sums []byte, name string) (string, error) {
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			if !sha256Re.MatchString(f[0]) {
				return "", fmt.Errorf("SHA256SUMS: malformed hash for %s", name)
			}
			return f[0], nil
		}
	}
	return "", fmt.Errorf("%s is not listed in SHA256SUMS", name)
}

// extractBinary writes the `ostra` entry of a tar.gz to w. Every entry name is
// checked (no absolute path, no ..), but only the regular file named ostra is
// read; LICENSE and anything else is skipped.
func extractBinary(archive []byte, w io.Writer) error {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("not a gzip archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	found := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		name := hdr.Name
		if path.IsAbs(name) || hasDotDot(name) {
			return fmt.Errorf("unsafe entry name %q", name)
		}
		if path.Clean(name) != "ostra" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("entry %q is not a regular file", name)
		}
		if found {
			return errors.New("archive holds several ostra entries")
		}
		n, err := io.Copy(w, io.LimitReader(tr, maxBinaryBytes+1))
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		if n > maxBinaryBytes {
			return fmt.Errorf("ostra is larger than %d bytes", maxBinaryBytes)
		}
		found = true
	}
	if !found {
		return errors.New("archive has no ostra entry")
	}
	return nil
}

func hasDotDot(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// checkMagic is a cheap sanity check: the extracted file must start like an
// executable of the target OS. It is never run.
func checkMagic(f *os.File, goos string) error {
	var head [4]byte
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return errors.New("ostra is empty or truncated")
	}
	h := string(head[:])
	switch goos {
	case "linux":
		if h == "\x7fELF" {
			return nil
		}
	case "darwin":
		switch h {
		case "\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe":
			return nil
		}
	}
	return fmt.Errorf("ostra is not a %s executable", goos)
}
