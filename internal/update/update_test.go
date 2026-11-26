package update_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/update"
)

const elfMagic = "\x7fELF"

type entry struct {
	name string
	body string
	typ  byte
}

func tarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: typ}
		if typ == tar.TypeSymlink {
			hdr.Linkname = "/etc/passwd"
			hdr.Size = 0
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if typ == tar.TypeReg {
			_, err := tw.Write([]byte(e.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

func sumLine(data []byte, name string) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]) + "  " + name + "\n"
}

// site is a fake downloads site that records every request.
type site struct {
	srv *httptest.Server

	mu      sync.Mutex
	paths   []string
	headers []http.Header

	files map[string][]byte
}

func newSite(t *testing.T, files map[string][]byte) *site {
	t.Helper()
	s := &site{files: files}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.headers = append(s.headers, r.Header.Clone())
		s.mu.Unlock()
		body, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *site) requested() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

func updater(base string) *update.Updater {
	return update.New(base, "linux", "amd64", 5*time.Second, 5*time.Second)
}

// release stages version v with the given archive and sums.
func release(v string, archive []byte, sums string) map[string][]byte {
	name := "ostra_" + v + "_linux_amd64.tar.gz"
	return map[string][]byte{
		"/latest/download/VERSION":       []byte(v + "\n"),
		"/download/" + v + "/" + name:    archive,
		"/download/" + v + "/SHA256SUMS": []byte(sums),
	}
}

func goodRelease(t *testing.T, v, content string) map[string][]byte {
	archive := tarGz(t, entry{name: "ostra", body: content}, entry{name: "LICENSE", body: "MIT"})
	return release(v, archive, sumLine(archive, "ostra_"+v+"_linux_amd64.tar.gz"))
}

// target writes a fake installed binary and returns its path.
func target(t *testing.T, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ostra")
	require.NoError(t, os.WriteFile(p, []byte(elfMagic+"old"), mode))
	require.NoError(t, os.Chmod(p, mode))
	return p
}

func dirEntries(t *testing.T, p string) []string {
	ents, err := os.ReadDir(filepath.Dir(p))
	require.NoError(t, err)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func TestValidVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.7.0":                      true,
		"v1.2.3-rc.1":                 true,
		"v1.0.0/../../x":              false,
		"v1.0.0\n":                    false,
		"1.0.0":                       false,
		"v":                           false,
		"vx":                          false,
		"":                            false,
		"<html>":                      false,
		"v" + strings.Repeat("1", 64): false,
	} {
		assert.Equal(t, want, update.ValidVersion(v), "%q", v)
	}
}

func TestCompareIsNumeric(t *testing.T) {
	a, ok := update.ParseRelease("v0.10.0")
	require.True(t, ok)
	b, ok := update.ParseRelease("v0.9.0")
	require.True(t, ok)
	assert.Equal(t, 1, update.Compare(a, b))
	assert.Equal(t, -1, update.Compare(b, a))
	assert.Equal(t, 0, update.Compare(a, a))

	for _, v := range []string{"dev", "", "unknown", "(devel)", "v0.7.0-3-gabcdef-dirty", "v0.0.0-20260101-abcdef", "v1.2.3-rc.1", "v99999999999999999999.0.0"} {
		assert.False(t, update.IsRelease(v), "%q", v)
	}
}

func TestLatest(t *testing.T) {
	s := newSite(t, map[string][]byte{"/latest/download/VERSION": []byte("  v1.2.3 \r\n")})
	v, err := updater(s.srv.URL).Latest(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "v1.2.3", v)

	// Trailing slash on the base is tolerated.
	v, err = updater(s.srv.URL + "/").Latest(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "v1.2.3", v)
}

func TestLatestRejectsHostileContent(t *testing.T) {
	for name, body := range map[string]string{
		"traversal": "v1.0.0/../../x",
		"html":      "<!doctype html><html><body>404</body></html>",
		"huge":      strings.Repeat("v1.0.0", 1000),
		"empty":     "",
		"no v":      "1.2.3",
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, map[string][]byte{"/latest/download/VERSION": []byte(body)})
			_, err := updater(s.srv.URL).Latest(context.Background())
			require.Error(t, err)
		})
	}
}

func TestLatestHTTPError(t *testing.T) {
	s := newSite(t, nil)
	_, err := updater(s.srv.URL).Latest(context.Background())
	require.ErrorContains(t, err, "HTTP 404")
	assert.NotErrorIs(t, err, client.ErrTimeout)
}

func TestLatestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	u := update.New(srv.URL, "linux", "amd64", 50*time.Millisecond, time.Second)
	_, err := u.Latest(context.Background())
	assert.ErrorIs(t, err, client.ErrTimeout)
}

func TestInstallReplacesBinary(t *testing.T) {
	s := newSite(t, goodRelease(t, "v9.9.9", elfMagic+"new"))
	exe := target(t, 0o750)

	require.NoError(t, updater(s.srv.URL+"/").Install(context.Background(), "v9.9.9", exe))

	got, err := os.ReadFile(exe)
	require.NoError(t, err)
	assert.Equal(t, elfMagic+"new", string(got))
	st, err := os.Stat(exe)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o750), st.Mode().Perm())
	assert.Equal(t, []string{"ostra"}, dirEntries(t, exe), "no temp file left behind")
}

func TestInstallSendsNoCredentials(t *testing.T) {
	s := newSite(t, goodRelease(t, "v9.9.9", elfMagic+"new"))
	u := updater(s.srv.URL)
	_, err := u.Latest(context.Background())
	require.NoError(t, err)
	require.NoError(t, u.Install(context.Background(), "v9.9.9", target(t, 0o755)))

	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.headers, 3)
	for _, h := range s.headers {
		assert.Empty(t, h.Get("Authorization"))
		assert.Empty(t, h.Get("X-API-Key"))
		assert.Empty(t, h.Get("Cookie"))
	}
}

func TestInstallLeavesBinaryUntouched(t *testing.T) {
	const name = "ostra_v9.9.9_linux_amd64.tar.gz"
	good := tarGz(t, entry{name: "ostra", body: elfMagic + "new"})

	cases := map[string]struct {
		files   map[string][]byte
		wantErr string
	}{
		"checksum mismatch": {
			files:   release("v9.9.9", good, strings.Repeat("0", 64)+"  "+name+"\n"),
			wantErr: "checksum mismatch",
		},
		"archive not listed": {
			files:   release("v9.9.9", good, sumLine(good, "other.tar.gz")),
			wantErr: "not listed in SHA256SUMS",
		},
		"malformed hash": {
			files:   release("v9.9.9", good, "zz  "+name+"\n"),
			wantErr: "malformed hash",
		},
		"corrupt gzip": {
			files:   release("v9.9.9", []byte("not a gzip"), sumLine([]byte("not a gzip"), name)),
			wantErr: "not a gzip",
		},
		"traversal entry": {
			files: func() map[string][]byte {
				a := tarGz(t, entry{name: "../evil", body: "x"}, entry{name: "ostra", body: elfMagic + "new"})
				return release("v9.9.9", a, sumLine(a, name))
			}(),
			wantErr: "unsafe entry name",
		},
		"absolute entry": {
			files: func() map[string][]byte {
				a := tarGz(t, entry{name: "/etc/evil", body: "x"}, entry{name: "ostra", body: elfMagic + "new"})
				return release("v9.9.9", a, sumLine(a, name))
			}(),
			wantErr: "unsafe entry name",
		},
		"ostra is a symlink": {
			files: func() map[string][]byte {
				a := tarGz(t, entry{name: "ostra", typ: tar.TypeSymlink})
				return release("v9.9.9", a, sumLine(a, name))
			}(),
			wantErr: "not a regular file",
		},
		"no ostra entry": {
			files: func() map[string][]byte {
				a := tarGz(t, entry{name: "LICENSE", body: "MIT"})
				return release("v9.9.9", a, sumLine(a, name))
			}(),
			wantErr: "no ostra entry",
		},
		"not an executable": {
			files: func() map[string][]byte {
				a := tarGz(t, entry{name: "ostra", body: "<html>oops</html>"})
				return release("v9.9.9", a, sumLine(a, name))
			}(),
			wantErr: "not a linux executable",
		},
		"empty ostra": {
			files: func() map[string][]byte {
				a := tarGz(t, entry{name: "ostra"})
				return release("v9.9.9", a, sumLine(a, name))
			}(),
			wantErr: "empty or truncated",
		},
		"archive missing": {
			files:   map[string][]byte{"/download/v9.9.9/SHA256SUMS": []byte(sumLine(good, name))},
			wantErr: "HTTP 404",
		},
	}
	for label, tc := range cases {
		t.Run(label, func(t *testing.T) {
			s := newSite(t, tc.files)
			exe := target(t, 0o755)
			before, err := os.ReadFile(exe)
			require.NoError(t, err)

			err = updater(s.srv.URL).Install(context.Background(), "v9.9.9", exe)
			require.ErrorContains(t, err, tc.wantErr)

			after, err := os.ReadFile(exe)
			require.NoError(t, err)
			assert.Equal(t, before, after, "binary changed")
			assert.Equal(t, []string{"ostra"}, dirEntries(t, exe), "temp file left behind")
		})
	}
}

func TestInstallTruncatedDownload(t *testing.T) {
	const name = "ostra_v9.9.9_linux_amd64.tar.gz"
	archive := tarGz(t, entry{name: "ostra", body: elfMagic + strings.Repeat("x", 4096)})
	sums := sumLine(archive, name)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "SHA256SUMS") {
			_, _ = w.Write([]byte(sums))
			return
		}
		// Announce the whole archive, send half of it, then cut the connection.
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write(archive[:len(archive)/2])
	}))
	t.Cleanup(srv.Close)

	exe := target(t, 0o755)
	before, _ := os.ReadFile(exe)
	err := updater(srv.URL).Install(context.Background(), "v9.9.9", exe)
	require.Error(t, err)
	after, _ := os.ReadFile(exe)
	assert.Equal(t, before, after)
	assert.Equal(t, []string{"ostra"}, dirEntries(t, exe))
}

func TestInstallOversizedBody(t *testing.T) {
	// SHA256SUMS is capped at 64 KiB.
	s := newSite(t, map[string][]byte{"/download/v9.9.9/SHA256SUMS": bytes.Repeat([]byte("a"), 70<<10)})
	exe := target(t, 0o755)
	err := updater(s.srv.URL).Install(context.Background(), "v9.9.9", exe)
	require.ErrorContains(t, err, "larger than")
	assert.Equal(t, []string{"ostra"}, dirEntries(t, exe))
}

func TestInstallUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	s := newSite(t, goodRelease(t, "v9.9.9", elfMagic+"new"))
	exe := target(t, 0o755)
	dir := filepath.Dir(exe)
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	before, _ := os.ReadFile(exe)

	err := updater(s.srv.URL).Install(context.Background(), "v9.9.9", exe)
	require.ErrorIs(t, err, update.ErrNotWritable)
	assert.ErrorContains(t, err, "install.sh")
	assert.ErrorContains(t, err, "sudo")
	assert.Empty(t, s.requested(), "nothing is downloaded when the target is unwritable")

	after, _ := os.ReadFile(exe)
	assert.Equal(t, before, after)
	assert.Equal(t, []string{"ostra"}, dirEntries(t, exe))
}

func TestInstallRejectsInvalidVersionAndPlatform(t *testing.T) {
	s := newSite(t, nil)
	exe := target(t, 0o755)
	err := updater(s.srv.URL).Install(context.Background(), "v1.0.0/../../x", exe)
	require.ErrorContains(t, err, "invalid version")
	assert.Empty(t, s.requested())

	u := update.New(s.srv.URL, "windows", "amd64", time.Second, time.Second)
	err = u.Install(context.Background(), "v1.0.0", exe)
	require.ErrorIs(t, err, update.ErrUnsupported)
}

func TestValidBaseURL(t *testing.T) {
	assert.NoError(t, update.ValidBaseURL("https://mirror.example/ostra"))
	assert.NoError(t, update.ValidBaseURL("http://127.0.0.1:8000"))
	for _, bad := range []string{"", "mirror.example/ostra", "file:///etc", "ftp://x/y", "https://"} {
		assert.Error(t, update.ValidBaseURL(bad), "%q", bad)
	}
}
