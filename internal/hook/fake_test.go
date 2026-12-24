package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeTrigger struct {
	ID      string  `json:"id"`
	Slug    string  `json:"slug"`
	Name    string  `json:"name"`
	GroupID *string `json:"group_id,omitempty"`
	Foreign bool    `json:"-"` // another account's, shared with this one
}

type sent struct {
	Slug string
	Meta map[string]any
}

// fakeAPI is an in-memory Ostrakon API.
type fakeAPI struct {
	*httptest.Server
	mu       sync.Mutex
	triggers []fakeTrigger
	groups   []remoteGroup
	events   []sent
	requests []string // "METHOD path"
	raw      []string // every request: headers and body
	keys     []string
	auth     []string
	status   map[string]int    // "METHOD /path" (prefix) -> forced status
	body     map[string]string // the body of a forced status, by the same prefix
	pageSize int               // 0: a plain array
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{status: map[string]int{}, body: map[string]string{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	line := r.Method + " " + path
	f.requests = append(f.requests, line)
	f.raw = append(f.raw, fmt.Sprintf("%s %s %v %s", r.Method, r.URL.String(), r.Header, body))
	f.keys = append(f.keys, r.Header.Get("X-API-Key"))
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	for prefix, code := range f.status {
		if strings.HasPrefix(line, prefix) {
			if code >= 300 && code < 400 {
				w.Header().Set("Location", "/elsewhere")
			}
			w.WriteHeader(code)
			_, _ = io.WriteString(w, f.body[prefix])
			return
		}
	}
	answer := func(code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	str := func(k string) string { s, _ := in[k].(string); return s }

	switch {
	case line == "GET /triggers" && r.URL.Query().Get("owner") == "personal":
		own := []fakeTrigger{}
		for _, t := range f.triggers {
			if !t.Foreign {
				own = append(own, t)
			}
		}
		answer(200, own)
	case line == "GET /triggers":
		if f.pageSize == 0 {
			answer(200, append([]fakeTrigger{}, f.triggers...))
			return
		}
		from := 0
		_, _ = fmt.Sscanf(r.URL.Query().Get("cursor"), "%d", &from)
		to := min(from+f.pageSize, len(f.triggers))
		answer(200, map[string]any{"data": f.triggers[from:to],
			"cursor": map[string]any{"next": fmt.Sprint(to), "has_more": to < len(f.triggers)}})
	case line == "POST /triggers":
		for _, t := range f.triggers {
			if t.Name == str("name") || t.Slug == str("slug") {
				answer(409, map[string]string{"error": "slug_exists"})
				return
			}
		}
		t := fakeTrigger{ID: uuid.NewString(), Slug: str("slug"), Name: str("name")}
		if g := str("group_id"); g != "" {
			t.GroupID = &g
		}
		f.triggers = append(f.triggers, t)
		answer(201, t)
	case line == "GET /groups":
		answer(200, append([]remoteGroup{}, f.groups...))
	case line == "POST /groups":
		g := remoteGroup{ID: uuid.NewString(), Name: str("name")}
		f.groups = append(f.groups, g)
		answer(201, g)
	case r.Method == "PATCH" && strings.HasPrefix(path, "/triggers/"):
		for i := range f.triggers {
			if f.triggers[i].ID == strings.TrimPrefix(path, "/triggers/") {
				g := str("group_id")
				f.triggers[i].GroupID = &g
				answer(200, f.triggers[i])
				return
			}
		}
		w.WriteHeader(404)
	case r.Method == "POST" && strings.HasSuffix(path, "/events"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/triggers/"), "/events")
		for _, t := range f.triggers {
			if t.ID == id {
				meta, _ := in["metadata"].(map[string]any)
				f.events = append(f.events, sent{t.Slug, meta})
				w.WriteHeader(202)
				return
			}
		}
		w.WriteHeader(404)
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeAPI) slugs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		out = append(out, e.Slug)
	}
	return out
}

func (f *fakeAPI) eventsOf(slug string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, e := range f.events {
		if e.Slug == slug {
			out = append(out, e.Meta)
		}
	}
	return out
}

func (f *fakeAPI) count(line string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.HasPrefix(r, line) {
			n++
		}
	}
	return n
}

// harness is a temporary home with a hook configuration pointing at a fake API.
type harness struct {
	t       *testing.T
	api     *fakeAPI
	home    string
	runner  *Runner
	mu      sync.Mutex
	pending [][]byte // jobs waiting for the grace period
	drains  [][]byte // jobs waiting for the state lock
}

const testKey = "hook-test-value"

func isolate(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("USER", "alice")
	for _, name := range []string{"OSTRA_HOOK_API_KEY", "OSTRA_HOOK_CONFIG", "OSTRA_ENDPOINT", "OSTRA_API_KEY",
		"OSTRA_API_KEY_FILE", "OSTRAKON_TICKET", "OSTRAKON_SESSION_LABEL"} {
		t.Setenv(name, "")
	}
	return home
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, home: isolate(t), api: newFakeAPI(t)}
	h.runner = &Runner{Sleep: func(time.Duration) {}}
	h.runner.Spawn = func(data []byte) error {
		var j job
		require.NoError(t, json.Unmarshal(data, &j))
		assert.NotContains(t, string(data), testKey)
		// Both kinds wait in their own process: the test says when they run.
		if j.Confirm != nil || j.Drain {
			h.mu.Lock()
			if j.Drain {
				h.drains = append(h.drains, data)
			} else {
				h.pending = append(h.pending, data)
			}
			h.mu.Unlock()
			return nil
		}
		h.runner.Deliver(bytes.NewReader(data))
		return nil
	}
	h.write(".config/ostra/key", testKey+"\n", 0o600)
	h.config(nil)
	return h
}

func (h *harness) write(rel, content string, mode os.FileMode) string {
	path := filepath.Join(h.home, rel)
	require.NoError(h.t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(h.t, os.WriteFile(path, []byte(content), mode))
	require.NoError(h.t, os.Chmod(path, mode))
	return path
}

// config writes hooks.json: the working defaults plus extra.
func (h *harness) config(extra map[string]any) {
	cfg := map[string]any{"api_url": h.api.URL, "api_key_file": "~/.config/ostra/key"}
	for k, v := range extra {
		cfg[k] = v
	}
	data, err := json.Marshal(cfg)
	require.NoError(h.t, err)
	h.write(".config/ostra/hooks.json", string(data), 0o600)
}

// hook runs one hook call and returns its stdout.
func (h *harness) hook(event string, payload map[string]any) string {
	p := map[string]any{"session_id": "s1", "cwd": h.home, "hook_event_name": event}
	for k, v := range payload {
		p[k] = v
	}
	data, err := json.Marshal(p)
	require.NoError(h.t, err)
	var out bytes.Buffer
	h.runner.Handle("codex", event, bytes.NewReader(data), &out)
	return out.String()
}

// grace ends the grace period of every pending failure.
func (h *harness) grace() {
	h.mu.Lock()
	jobs := h.pending
	h.pending = nil
	h.mu.Unlock()
	for _, j := range jobs {
		h.runner.Deliver(bytes.NewReader(j))
	}
}

// drain runs the processes started for a busy lock.
func (h *harness) drain() {
	h.mu.Lock()
	jobs := h.drains
	h.drains = nil
	h.mu.Unlock()
	for _, j := range jobs {
		h.runner.Deliver(bytes.NewReader(j))
	}
}

// files returns the content of every file under the cache and state dirs.
func (h *harness) files() string {
	var all strings.Builder
	for _, dir := range []string{".cache", ".state"} {
		_ = filepath.WalkDir(filepath.Join(h.home, dir), func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				data, _ := os.ReadFile(path)
				fmt.Fprintf(&all, "== %s\n%s\n", path, data)
			}
			return nil
		})
	}
	return all.String()
}

func (h *harness) failLog() string {
	data, _ := os.ReadFile(filepath.Join(h.home, ".state", "ostra", "failed.log"))
	return string(data)
}

func systemMessage(t *testing.T, out string) string {
	if out == "" {
		return ""
	}
	var m map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &m), "output must be one JSON object: %q", out)
	require.Len(t, m, 1)
	require.Contains(t, m, "systemMessage")
	return m["systemMessage"]
}
