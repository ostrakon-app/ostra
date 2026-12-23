package hook

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checkout creates a git directory on a branch and returns its root.
func checkout(t *testing.T, root, branch string) string {
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".git"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/"+branch+"\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg", "sub"), 0o700))
	return root
}

func TestPrivacy(t *testing.T) {
	h := newHarness(t)
	root := checkout(t, filepath.Join(h.home, "github.com", "me", "proj"), "abc-12-fix")
	cwd := filepath.Join(root, "pkg", "sub")
	file := filepath.Join(root, "pkg", "main.go")
	send := func(cfg m) m {
		h.config(cfg)
		before := len(h.api.eventsOf("codex-tool-use"))
		h.hook("PreToolUse", m{"cwd": cwd, "tool_name": "Edit", "tool_input": m{"file_path": file}})
		events := h.api.eventsOf("codex-tool-use")
		require.Len(t, events, before+1)
		return events[before]
	}

	e := send(nil)
	assert.Equal(t, "proj", e["cwd"])
	assert.Equal(t, "main.go", e["file"])
	assert.Equal(t, "project:proj", e["domain"])

	e = send(m{"detail": "paths"})
	assert.Equal(t, "pkg/sub", e["cwd"])
	assert.Equal(t, "pkg/main.go", e["file"])

	e = send(m{"detail": " FULL "})
	assert.Equal(t, cwd, e["cwd"])
	assert.Equal(t, file, e["file"])

	e = send(m{"detail": "full", "cwd": "none", "file": "none", "host": "off", "user": "off"})
	for _, k := range []string{"cwd", "file", "host", "user"} {
		assert.NotContains(t, e, k)
	}

	// An invalid value takes the minimal value of its field, and is reported.
	bad := m{"detail": "full", "cwd": "everything", "file": 3, "host": "no"}
	e = send(bad)
	assert.Equal(t, "proj", e["cwd"])
	assert.Equal(t, "main.go", e["file"])
	assert.Contains(t, e, "host")
	msg := systemMessage(t, h.hook("SessionStart", m{"session_id": "bad"}))
	for _, field := range []string{`"cwd"`, `"file"`, `"host"`} {
		assert.Contains(t, msg, field)
	}
	assert.Equal(t, "proj", send(m{"detail": "whatever"})["cwd"])

	// The agent's section wins over the common values.
	e = send(m{"detail": "full", "agents": m{"codex": m{"detail": "paths"}, "other": m{"cwd": "none"}}})
	assert.Equal(t, "pkg/sub", e["cwd"])

	// A relative file path is reduced too.
	h.config(nil)
	h.hook("PreToolUse", m{"cwd": cwd, "session_id": "rel", "tool_name": "Read", "tool_input": m{"file_path": "dir/x.go"}})
	all := h.api.eventsOf("codex-tool-use")
	assert.Equal(t, "x.go", all[len(all)-1]["file"])
}

func TestDomainTicketAndLabel(t *testing.T) {
	h := newHarness(t)
	work := checkout(t, filepath.Join(h.home, "work", "tool"), "abc-316-fix-x")
	notes := filepath.Join(h.home, "courses", "y1", "algo", "tp2")
	require.NoError(t, os.MkdirAll(notes, 0o700))
	h.config(m{"domain_rules": []string{filepath.ToSlash(h.home) + "/courses=course:{rel:2}"}})
	t.Setenv("OSTRAKON_SESSION_LABEL", "night")

	h.hook("Stop", m{"turn_id": "a", "cwd": work})
	h.hook("Stop", m{"turn_id": "b", "cwd": notes})
	t.Setenv("OSTRAKON_TICKET", "X-1")
	h.hook("Stop", m{"turn_id": "c", "cwd": work})

	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 3)
	assert.Equal(t, "project:tool", ends[0]["domain"])
	assert.Equal(t, "ABC-316", ends[0]["ticket"])
	assert.Equal(t, "night", ends[0]["session_label"])
	assert.Equal(t, "course:y1/algo", ends[1]["domain"])
	assert.Equal(t, "", ends[1]["ticket"])
	assert.Equal(t, "X-1", ends[2]["ticket"])
}

func TestWorktreeBranch(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, "main", ".git", "worktrees", "wt")
	wt := filepath.Join(root, "wt")
	require.NoError(t, os.MkdirAll(gitDir, 0o700))
	require.NoError(t, os.MkdirAll(wt, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/ost-454\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o600))
	t.Setenv("OSTRAKON_TICKET", "")
	assert.Equal(t, "OST-454", ticket(wt))
}

func TestNoLoginSessionNoNormalKey(t *testing.T) {
	h := newHarness(t)
	// Everything the other commands would authenticate with.
	h.write(".config/ostra/auth.json", `{"access_token":"stored-session","refresh_token":"stored-session","expires_in":3600,"saved_at":"2020-01-01T00:00:00Z"}`, 0o600)
	h.write(".config/ostra/config.yaml", "endpoint: "+h.api.URL+"/api/v1\napi_key: CONFIG_SECRET\napi_key_file: "+
		h.write("normal-key", "FILE_SECRET", 0o600)+"\n", 0o600)
	t.Setenv("OSTRA_API_KEY", "ENV_SECRET")
	h.write(".config/ostra/hooks.json", `{}`, 0o600)

	msg := systemMessage(t, h.hook("SessionStart", nil))
	assert.Contains(t, msg, "no API key")
	assert.Contains(t, msg, "`ostra hook setup codex`")
	assert.Contains(t, msg, "Hooks for coding agents")
	h.hook("UserPromptSubmit", m{"turn_id": "t"})
	assert.Empty(t, h.api.requests, "no key: no request at all")
	assert.NoDirExists(t, filepath.Join(cacheDir(), "state"))
	assert.Empty(t, h.hook("SessionStart", nil), "once per session")

	// The endpoint of ostra's config is used, with the hook key only.
	t.Setenv("OSTRA_HOOK_API_KEY", testKey)
	h.hook("UserPromptSubmit", m{"turn_id": "t"})
	assert.Equal(t, []string{"codex-user-prompt"}, h.api.slugs())
	for i := range h.api.requests {
		assert.Equal(t, testKey, h.api.keys[i])
		assert.Empty(t, h.api.auth[i])
	}
}

func TestKeyPrecedence(t *testing.T) {
	h := newHarness(t)
	h.write("agent-key", "\n  agent-key  \n", 0o600)
	h.config(m{"agents": m{"codex": m{"api_key_file": "~/agent-key"}}})
	assert.Equal(t, "agent-key", loadSettings(codex{}).key)
	t.Setenv("OSTRA_HOOK_API_KEY", "env-key")
	assert.Equal(t, "env-key", loadSettings(codex{}).key)
	t.Setenv("OSTRA_HOOK_API_KEY", "")
	h.config(nil)
	assert.Equal(t, testKey, loadSettings(codex{}).key)
}

func TestEndpointNormalisation(t *testing.T) {
	for in, want := range map[string]string{
		"o.example.com":             "https://o.example.com/api/v1",
		"https://o.example.com/":    "https://o.example.com/api/v1",
		"http://h:1/api/v1/":        "http://h:1/api/v1",
		"https://o.example.com/ost": "https://o.example.com/ost/api/v1",
	} {
		assert.Equal(t, want, apiBase(in), in)
	}
}

func TestConfigOverrideAndMalformed(t *testing.T) {
	h := newHarness(t)
	for _, content := range []string{"{not json", "[]", `{"agents":[]}`, `{"api_url":5}`, `{"agents":{"codex":1}}`} {
		h.write("other.json", content, 0o600)
		t.Setenv("OSTRA_HOOK_CONFIG", filepath.Join(h.home, "other.json"))
		msg := systemMessage(t, h.hook("SessionStart", m{"session_id": content}))
		assert.Contains(t, msg, "other.json", content)
		assert.Contains(t, msg, "Telemetry is off", content)
		h.hook("UserPromptSubmit", nil)
	}
	t.Setenv("OSTRA_HOOK_CONFIG", filepath.Join(h.home, "missing.json"))
	assert.Contains(t, systemMessage(t, h.hook("SessionStart", m{"session_id": "m"})), "missing.json")
	assert.Empty(t, h.api.requests)
}

func TestMissingEndpoint(t *testing.T) {
	h := newHarness(t)
	h.write(".config/ostra/hooks.json", `{"api_key_file":"key"}`, 0o600) // relative to the config dir
	msg := systemMessage(t, h.hook("SessionStart", nil))
	assert.Contains(t, msg, "no API URL")
	assert.NotContains(t, msg, "no API key")
}

func TestReadableKeyFileIsReported(t *testing.T) {
	h := newHarness(t)
	h.write(".config/ostra/key", testKey, 0o640)
	msg := systemMessage(t, h.hook("SessionStart", nil))
	assert.Contains(t, msg, "readable by other users")
	assert.NotContains(t, msg, testKey)
	assert.NotContains(t, msg, "Telemetry is off")
	assert.Equal(t, []string{"codex-session-start"}, h.api.slugs())
}

func TestSessionStartCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		want   string
	}{
		"key refused": {401, "rejected (401)"},
		"scope":       {403, "trigger:read scope (403)"},
		"redirect":    {301, "redirects (HTTP 301)"},
		"server":      {500, "HTTP 500"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.api.status["GET /triggers"] = tc.status
			msg := systemMessage(t, h.hook("SessionStart", nil))
			assert.Contains(t, msg, tc.want)
			assert.Equal(t, tc.status == 401 || tc.status == 403,
				strings.Contains(msg, "`ostra hook setup codex`"), msg)
			assert.NotContains(t, msg, testKey)
			assert.Empty(t, h.hook("SessionStart", nil), "once per session")
			assert.Zero(t, h.api.count("POST /triggers"), "a failed list creates nothing")
			assert.Zero(t, h.api.count("GET /elsewhere"), "a redirect is not followed")
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		h := newHarness(t)
		h.config(m{"api_url": "http://user:URLSECRET@127.0.0.1:1"})
		out := h.hook("SessionStart", nil)
		assert.Contains(t, systemMessage(t, out), "unreachable")
		assert.NotContains(t, out+h.failLog(), "URLSECRET")
	})

	t.Run("healthy setup, then no request", func(t *testing.T) {
		h := newHarness(t)
		assert.Empty(t, h.hook("SessionStart", nil))
		h.runner.Spawn = func([]byte) error { return nil }
		before := len(h.api.requests)
		assert.Empty(t, h.hook("SessionStart", m{"session_id": "s2"}))
		assert.Len(t, h.api.requests, before)
	})

	t.Run("short budget", func(t *testing.T) {
		h := newHarness(t)
		release := make(chan struct{})
		slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
		defer slow.Close()
		defer close(release)
		h.config(m{"api_url": slow.URL})
		h.runner.Spawn = func([]byte) error { return nil }
		start := time.Now()
		assert.Contains(t, systemMessage(t, h.hook("SessionStart", nil)), "unreachable")
		assert.Less(t, time.Since(start), 3*time.Second)
	})
}

func TestRefusedSendIsReportedAtNextStart(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	h.api.status["POST /triggers/"] = 403
	h.hook("UserPromptSubmit", nil)
	msg := systemMessage(t, h.hook("SessionStart", m{"session_id": "next"}))
	assert.Contains(t, msg, "trigger:hit scope")
}

func TestRedirectDoesNotCarryTheKey(t *testing.T) {
	h := newHarness(t)
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	h.config(m{"api_url": redirect.URL})
	h.hook("SessionStart", nil)
	h.hook("UserPromptSubmit", nil)
	assert.Zero(t, hits.Load())
}

// A send is refused with a 403 for more than one reason, told apart by the
// answer of the server. None of its text is kept.
func TestRefusedSendNamesItsReason(t *testing.T) {
	const scope, owner = "trigger:hit scope", "another account"
	for name, tc := range map[string]struct {
		body        string
		want, not   string
		setupAdvice bool
	}{
		"missing scope": {`{"error":"forbidden","message":"insufficient permissions (required scope: trigger:hit:0b9a)"}`,
			"lacks the trigger:hit scope", owner, true},
		"not the owner": {`{"error":"forbidden","message":"trigger does not belong to your account"}`,
			owner, scope, false},
		"unknown answer": {`{"error":"forbidden","message":"servertext"}`, "403 on send", "lacks", true},
		"no body":        {"", "403 on send", "lacks", true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.api.status["POST /triggers/"] = 403
			h.api.body["POST /triggers/"] = tc.body
			h.hook("UserPromptSubmit", nil)
			data, err := os.ReadFile(theStore(h).failFile())
			require.NoError(t, err)
			for _, text := range []string{"servertext", "insufficient", "belong"} {
				assert.NotContains(t, string(data)+h.failLog(), text)
			}
			msg := systemMessage(t, h.hook("SessionStart", nil))
			assert.Contains(t, msg, tc.want)
			assert.NotContains(t, msg, tc.not)
			assert.NotContains(t, msg, "servertext")
			assert.Equal(t, tc.setupAdvice, strings.Contains(msg, "ostra hook setup"), msg)
		})
	}
}

// The refusal of one trigger of another account is not cleared by the events the
// other triggers accept.
func TestOwnershipRefusalOutlivesOtherSends(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	id := theStore(h).read().Triggers["codex-compact"]
	h.api.status["POST /triggers/"+id] = 403
	h.api.body["POST /triggers/"+id] = `{"error":"forbidden","message":"trigger does not belong to your account"}`
	h.hook("PreCompact", nil)
	h.hook("UserPromptSubmit", nil)
	assert.Contains(t, systemMessage(t, h.hook("SessionStart", nil)), "another account")
}

func refuseAsForeign(h *harness, id string) {
	h.api.status["POST /triggers/"+id] = 403
	h.api.body["POST /triggers/"+id] = `{"error":"forbidden","message":"trigger does not belong to your account"}`
}

func TestOwnershipRefusalClearedByThatTrigger(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	id := theStore(h).read().Triggers["codex-compact"]
	refuseAsForeign(h, id)
	h.hook("PreCompact", nil)
	delete(h.api.status, "POST /triggers/"+id)
	h.hook("PreCompact", nil)
	assert.NotContains(t, h.hook("SessionStart", nil), "another account")
}

// The owner deletes the trigger, as the warning asks: the hook makes its own.
func TestOwnershipRefusalClearedByDeletion(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", nil)
	id := theStore(h).read().Triggers["codex-compact"]
	refuseAsForeign(h, id)
	h.hook("PreCompact", nil)
	delete(h.api.status, "POST /triggers/"+id)
	h.api.triggers = slices.DeleteFunc(h.api.triggers, func(t fakeTrigger) bool { return t.ID == id })
	unthrottle(t, theStore(h))
	h.hook("PreCompact", nil)
	assert.Contains(t, h.api.slugs(), "codex-compact")
	assert.NotContains(t, h.hook("SessionStart", nil), "another account")
}
