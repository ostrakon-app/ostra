package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	updELF     = "\x7fELF"
	updArchive = "ostra_v9.9.9_linux_amd64.tar.gz"
)

// updSite serves a v9.9.9 release and records the requests.
type updSite struct {
	srv *httptest.Server

	mu      sync.Mutex
	paths   []string
	authed  bool
	version string
}

func newUpdSite(t *testing.T, version, content string, mutate func(files map[string][]byte)) *updSite {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range [][2]string{{"ostra", content}, {"LICENSE", "MIT"}} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: e[0], Mode: 0o755, Size: int64(len(e[1]))}))
		_, err := tw.Write([]byte(e[1]))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	sum := sha256.Sum256(buf.Bytes())

	name := "ostra_" + version + "_linux_amd64.tar.gz"
	files := map[string][]byte{
		"/latest/download/VERSION":             []byte(version + "\n"),
		"/download/" + version + "/" + name:    buf.Bytes(),
		"/download/" + version + "/SHA256SUMS": []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n"),
	}
	if mutate != nil {
		mutate(files)
	}

	s := &updSite{version: version}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" {
			s.authed = true
		}
		s.mu.Unlock()
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *updSite) requested() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// updEnv isolates the config, points update at base and fakes the running
// version, platform and binary. It returns the path of the fake binary.
func updEnv(t *testing.T, base, current string, mode os.FileMode) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	for _, k := range []string{"OSTRA_ENDPOINT", "OSTRA_OUTPUT", "OSTRA_API_KEY", "OSTRA_API_KEY_FILE", "OSTRA_TIMEOUT", "OSTRA_CONNECT_TIMEOUT"} {
		t.Setenv(k, "")
	}
	t.Setenv("OSTRA_BASE_URL", base)

	exe := filepath.Join(t.TempDir(), "ostra")
	require.NoError(t, os.WriteFile(exe, []byte(updELF+"old"), mode))
	require.NoError(t, os.Chmod(exe, mode))

	oldExe, oldOS, oldArch, oldVer := updateExecutable, updateGOOS, updateGOARCH, updateCurrentVersion
	updateExecutable = func() (string, error) { return exe, nil }
	updateGOOS, updateGOARCH = "linux", "amd64"
	updateCurrentVersion = func() string { return current }
	t.Cleanup(func() {
		updateExecutable, updateGOOS, updateGOARCH, updateCurrentVersion = oldExe, oldOS, oldArch, oldVer
		flagUpdateCheck, flagUpdateVersion, flagUpdateForce = false, "", false
		flagOutput, flagQuiet = "", false
	})
	return exe
}

// runUpdateCmd runs `ostra update <args>` through run(), capturing stdout and
// stderr.
func runUpdateCmd(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	oldErr := os.Stderr
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w
	args = append([]string{"update"}, args...)
	if !slices.Contains(args, "-o") {
		args = append(args, "-o", "table") // tests have no TTY: json would be the default
	}
	stdout = captureStdout(t, func() { code = run(args) })
	os.Stderr = oldErr
	require.NoError(t, w.Close())
	var buf bytes.Buffer
	_, err = io.Copy(&buf, r)
	require.NoError(t, err)
	return code, stdout, buf.String()
}

func fileHash(t *testing.T, p string) string {
	data, err := os.ReadFile(p)
	require.NoError(t, err)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestUpdate_UpToDate(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	exe := updEnv(t, s.srv.URL, "v9.9.9", 0o755)
	before := fileHash(t, exe)

	code, out, _ := runUpdateCmd(t)
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "up to date (v9.9.9)")
	assert.Equal(t, before, fileHash(t, exe))
	assert.Equal(t, []string{"/latest/download/VERSION"}, s.requested(), "only VERSION is fetched")
}

func TestUpdate_NewerReplacesBinary(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	exe := updEnv(t, s.srv.URL+"/", "v0.0.1", 0o750)

	code, out, errOut := runUpdateCmd(t)
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, "v0.0.1 -> v9.9.9\n", out)

	got, err := os.ReadFile(exe)
	require.NoError(t, err)
	assert.Equal(t, updELF+"new", string(got))
	st, err := os.Stat(exe)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o750), st.Mode().Perm())

	ents, err := os.ReadDir(filepath.Dir(exe))
	require.NoError(t, err)
	assert.Len(t, ents, 1, "no temp file left behind")
	assert.False(t, s.authed, "no credentials sent to the site")
}

func TestUpdate_NeedsNoConfigOrCredentials(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	updEnv(t, s.srv.URL, "v0.0.1", 0o755)
	// A key file that does not exist would fail every API command.
	t.Setenv("OSTRA_API_KEY_FILE", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("OSTRA_ENDPOINT", "http://127.0.0.1:1")

	code, _, errOut := runUpdateCmd(t)
	assert.Equal(t, 0, code, errOut)
}

func TestUpdate_NewerNumericNotString(t *testing.T) {
	s := newUpdSite(t, "v0.10.0", updELF+"new", nil)
	updEnv(t, s.srv.URL, "v0.9.0", 0o755)
	code, out, errOut := runUpdateCmd(t, "--check")
	assert.Equal(t, exitUpdateAvailable, code, errOut)
	assert.Equal(t, "v0.9.0 -> v0.10.0 available\n", out)
}

func TestUpdate_RemoteOlderDoesNotDowngrade(t *testing.T) {
	s := newUpdSite(t, "v1.0.0", updELF+"new", nil)
	exe := updEnv(t, s.srv.URL, "v2.0.0", 0o755)
	before := fileHash(t, exe)

	code, out, _ := runUpdateCmd(t)
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "not downgrading")
	assert.Equal(t, before, fileHash(t, exe))
	assert.Equal(t, []string{"/latest/download/VERSION"}, s.requested())
}

func TestUpdate_ChecksumMismatchKeepsBinary(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", func(files map[string][]byte) {
		files["/download/v9.9.9/SHA256SUMS"] = []byte(strings.Repeat("0", 64) + "  " + updArchive + "\n")
	})
	exe := updEnv(t, s.srv.URL, "v0.0.1", 0o755)
	before := fileHash(t, exe)

	code, out, errOut := runUpdateCmd(t)
	assert.Equal(t, 1, code)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "checksum mismatch")
	assert.Equal(t, before, fileHash(t, exe))
	ents, _ := os.ReadDir(filepath.Dir(exe))
	assert.Len(t, ents, 1)
}

func TestUpdate_MissingSumsEntryKeepsBinary(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", func(files map[string][]byte) {
		files["/download/v9.9.9/SHA256SUMS"] = []byte(strings.Repeat("0", 64) + "  other.tar.gz\n")
	})
	exe := updEnv(t, s.srv.URL, "v0.0.1", 0o755)
	before := fileHash(t, exe)

	code, _, errOut := runUpdateCmd(t)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "not listed in SHA256SUMS")
	assert.Equal(t, before, fileHash(t, exe))
}

func TestUpdate_UnwritableTargetShowsHint(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	exe := updEnv(t, s.srv.URL, "v0.0.1", 0o755)
	dir := filepath.Dir(exe)
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	before := fileHash(t, exe)

	code, _, errOut := runUpdateCmd(t)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "cannot write to "+dir)
	assert.Contains(t, errOut, "install.sh")
	assert.Contains(t, errOut, "sudo")
	assert.Equal(t, before, fileHash(t, exe))
	assert.Equal(t, []string{"/latest/download/VERSION"}, s.requested(), "no archive fetched")
}

func TestUpdate_CheckExitCodes(t *testing.T) {
	t.Run("up to date", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		exe := updEnv(t, s.srv.URL, "v9.9.9", 0o755)
		before := fileHash(t, exe)
		code, out, _ := runUpdateCmd(t, "--check")
		assert.Equal(t, 0, code)
		assert.Equal(t, "up to date (v9.9.9)\n", out)
		assert.Equal(t, before, fileHash(t, exe))
	})
	t.Run("available", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		exe := updEnv(t, s.srv.URL, "v0.0.1", 0o755)
		before := fileHash(t, exe)
		code, out, errOut := runUpdateCmd(t, "--check")
		assert.Equal(t, 10, code)
		assert.Equal(t, "v0.0.1 -> v9.9.9 available\n", out)
		assert.Empty(t, errOut, "update available is not an error")
		assert.Equal(t, before, fileHash(t, exe), "--check installs nothing")
		assert.Equal(t, []string{"/latest/download/VERSION"}, s.requested())
	})
	t.Run("404 is an error", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", func(files map[string][]byte) { delete(files, "/latest/download/VERSION") })
		updEnv(t, s.srv.URL, "v0.0.1", 0o755)
		code, _, errOut := runUpdateCmd(t, "--check")
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "HTTP 404")
	})
	t.Run("unreachable is an error", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		url := s.srv.URL
		s.srv.Close()
		updEnv(t, url, "v0.0.1", 0o755)
		code, _, _ := runUpdateCmd(t, "--check")
		assert.Equal(t, 1, code)
	})
	t.Run("timeout is 7", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		t.Cleanup(srv.Close)
		updEnv(t, srv.URL, "v0.0.1", 0o755)
		code, _, _ := runUpdateCmd(t, "--check", "--timeout", "50ms")
		assert.Equal(t, 7, code)
	})
}

func TestUpdate_CheckJSON(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	updEnv(t, s.srv.URL, "v0.0.1", 0o755)
	code, out, _ := runUpdateCmd(t, "--check", "-o", "json")
	assert.Equal(t, 10, code)

	var env struct {
		Data updateResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &env), out)
	got := env.Data
	assert.Equal(t, updateResult{Current: "v0.0.1", Latest: "v9.9.9", UpdateAvailable: true}, got)
}

func TestUpdate_VersionFlag(t *testing.T) {
	t.Run("served version installs", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		exe := updEnv(t, s.srv.URL, "v0.0.1", 0o755)
		code, out, errOut := runUpdateCmd(t, "--version", "v9.9.9")
		require.Equal(t, 0, code, errOut)
		assert.Equal(t, "v0.0.1 -> v9.9.9\n", out)
		got, _ := os.ReadFile(exe)
		assert.Equal(t, updELF+"new", string(got))
	})
	t.Run("another version is refused", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		exe := updEnv(t, s.srv.URL, "v0.0.1", 0o755)
		before := fileHash(t, exe)
		code, _, errOut := runUpdateCmd(t, "--version", "v0.8.0")
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "only the latest release (v9.9.9) can be installed with update")
		assert.Equal(t, before, fileHash(t, exe))
		assert.Equal(t, []string{"/latest/download/VERSION"}, s.requested())
	})
	t.Run("invalid format is refused before any request", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		updEnv(t, s.srv.URL, "v0.0.1", 0o755)
		code, _, errOut := runUpdateCmd(t, "--version", "v1/../../x")
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "invalid version")
		assert.Empty(t, s.requested())
	})
}

func TestUpdate_DevBuild(t *testing.T) {
	for _, cur := range []string{"dev", "", "unknown", "v0.7.0-3-gabcdef-dirty", "v0.0.0-20260102030405-abcdef123456"} {
		t.Run("refused "+cur, func(t *testing.T) {
			s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
			exe := updEnv(t, s.srv.URL, cur, 0o755)
			before := fileHash(t, exe)
			code, _, errOut := runUpdateCmd(t)
			assert.Equal(t, 1, code)
			assert.Contains(t, errOut, "dev build")
			assert.Contains(t, errOut, "--force")
			assert.Equal(t, before, fileHash(t, exe))
			assert.Empty(t, s.requested())
		})
	}

	t.Run("allowed with --force", func(t *testing.T) {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		exe := updEnv(t, s.srv.URL, "dev", 0o755)
		code, out, errOut := runUpdateCmd(t, "--force")
		require.Equal(t, 0, code, errOut)
		assert.Equal(t, "dev -> v9.9.9\n", out)
		got, _ := os.ReadFile(exe)
		assert.Equal(t, updELF+"new", string(got))
	})
}

func TestUpdate_ForceReinstallsServedVersion(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	exe := updEnv(t, s.srv.URL, "v9.9.9", 0o755)
	code, out, errOut := runUpdateCmd(t, "--force")
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, "v9.9.9 -> v9.9.9\n", out)
	got, _ := os.ReadFile(exe)
	assert.Equal(t, updELF+"new", string(got))
}

func TestUpdate_HostileVersionFile(t *testing.T) {
	for name, body := range map[string]string{
		"traversal": "v1.0.0/../../x",
		"html":      "<html>captive portal</html>",
		"huge":      strings.Repeat("v9.9.9", 5000),
	} {
		t.Run(name, func(t *testing.T) {
			s := newUpdSite(t, "v9.9.9", updELF+"new", func(files map[string][]byte) {
				files["/latest/download/VERSION"] = []byte(body)
			})
			exe := updEnv(t, s.srv.URL, "v0.0.1", 0o755)
			before := fileHash(t, exe)
			code, _, _ := runUpdateCmd(t)
			assert.Equal(t, 1, code)
			assert.Equal(t, before, fileHash(t, exe))
			assert.Equal(t, []string{"/latest/download/VERSION"}, s.requested())
		})
	}
}

func TestUpdate_BaseURLOverride(t *testing.T) {
	for _, suffix := range []string{"", "/"} {
		s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
		updEnv(t, s.srv.URL+suffix, "v0.0.1", 0o755)
		code, _, errOut := runUpdateCmd(t, "--check")
		assert.Equal(t, 10, code, "suffix %q: %s", suffix, errOut)
		assert.Equal(t, []string{"/latest/download/VERSION"}, s.requested(), "suffix %q", suffix)
	}

	updEnv(t, "not a url", "v0.0.1", 0o755)
	code, _, errOut := runUpdateCmd(t, "--check")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "OSTRA_BASE_URL")
}

func TestUpdate_UnsupportedPlatform(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	updEnv(t, s.srv.URL, "v0.0.1", 0o755)
	updateGOOS = "windows"
	code, _, errOut := runUpdateCmd(t)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "unsupported platform")
	assert.Empty(t, s.requested())
}

func TestUpdate_Quiet(t *testing.T) {
	s := newUpdSite(t, "v9.9.9", updELF+"new", nil)
	updEnv(t, s.srv.URL, "v0.0.1", 0o755)
	code, out, _ := runUpdateCmd(t, "--check", "--quiet")
	assert.Equal(t, 10, code)
	assert.Empty(t, out)
}
