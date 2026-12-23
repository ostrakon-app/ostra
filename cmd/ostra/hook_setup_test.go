package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/hook"
)

const (
	setupSession = "login-session-value"
	codexSlugs   = 9
)

type setupObj = map[string]any

type setupKeyEntry struct {
	id, key string
	scopes  []string
}

// setupAPI is an in-memory Ostrakon API with the routes setup uses.
type setupAPI struct {
	*httptest.Server
	mu       sync.Mutex
	triggers []setupObj
	groups   []setupObj
	keys     []setupKeyEntry
	revoked  []string
	lines    []string // "METHOD path"
	auths    []string // "session", "key", ""
	issued   []string // every key value handed out
	force    map[string]int
	hidden   map[string]bool // slugs taken by another account
	pageSize int
	onCreate func() // called when a key is created

	got   []string                 // every API key received
	delay map[string]time.Duration // as force, set before the first request
	after map[string]func()        // called while answering "METHOD path"
	limit int                      // trigger limit of the plan, 0: none
}

func newSetupAPI(t *testing.T) *setupAPI {
	f := &setupAPI{force: map[string]int{}, hidden: map[string]bool{},
		delay: map[string]time.Duration{}, after: map[string]func(){}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *setupAPI) addKey(scopes ...string) string {
	random := strings.ReplaceAll(uuid.NewString(), "-", "")
	key := "sk_" + random
	f.keys = append(f.keys, setupKeyEntry{key[:11], key, scopes})
	f.issued = append(f.issued, key)
	return key
}

func (f *setupAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	for prefix, d := range f.delay {
		kind, rest, ok := strings.Cut(prefix, ":")
		if !ok {
			kind, rest = "", prefix
		}
		line := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1")
		if strings.HasPrefix(line, rest) && (kind == "" || kind == "key" && r.Header.Get("X-API-Key") != "") {
			time.Sleep(d)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	line := r.Method + " " + path
	answer := func(code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if path == "/system/info" {
		answer(200, setupObj{"version": "0.13.0"})
		return
	}
	var apiKey *setupKeyEntry
	auth := ""
	if r.Header.Get("Authorization") == "Bearer "+setupSession {
		auth = "session"
	}
	if k := r.Header.Get("X-API-Key"); k != "" {
		auth = "key"
		f.got = append(f.got, k)
		for i := range f.keys {
			if f.keys[i].key == k {
				apiKey = &f.keys[i]
			}
		}
	}
	f.lines = append(f.lines, line)
	f.auths = append(f.auths, auth)
	for prefix, code := range f.force {
		kind, rest, ok := strings.Cut(prefix, ":")
		if !ok {
			kind, rest = "", prefix
		}
		if strings.HasPrefix(line, rest) && (kind == "" || kind == auth) {
			answer(code, setupObj{"error": "forced", "message": "forced refusal"})
			return
		}
	}
	if auth == "" || auth == "key" && apiKey == nil {
		answer(401, setupObj{"error": "unauthorized"})
		return
	}
	var in setupObj
	_ = json.Unmarshal(body, &in)
	if fn := f.after[line]; fn != nil {
		fn()
	}

	switch {
	case line == "GET /triggers":
		// As the server does, the list without owner adds the triggers shared with the account.
		list := append([]setupObj{}, f.triggers...)
		if r.URL.Query().Get("owner") == "personal" {
			list = slices.DeleteFunc(list, func(t setupObj) bool { return t["shared"] == true })
		}
		if f.pageSize == 0 {
			answer(200, list)
			return
		}
		from := 0
		_, _ = fmt.Sscanf(r.URL.Query().Get("cursor"), "%d", &from)
		to := min(from+f.pageSize, len(list))
		if from > 0 && f.force["second-page"] != 0 {
			w.WriteHeader(f.force["second-page"])
			return
		}
		answer(200, setupObj{"data": list[from:to],
			"cursor": setupObj{"next": fmt.Sprint(to), "has_more": to < len(list)}})
	case line == "POST /triggers":
		slug, _ := in["slug"].(string)
		if f.hidden[slug] {
			answer(409, setupObj{"error": "slug_exists"})
			return
		}
		if f.limit > 0 && len(f.triggers) >= f.limit {
			answer(403, setupObj{"error": "limit_reached", "message": "trigger limit reached for your plan"})
			return
		}
		tr := setupObj{"id": uuid.NewString(), "slug": slug, "name": in["name"]}
		if g, ok := in["group_id"]; ok {
			tr["group_id"] = g
		}
		f.triggers = append(f.triggers, tr)
		answer(201, tr)
	case r.Method == "PATCH" && strings.HasPrefix(path, "/triggers/"):
		for _, tr := range f.triggers {
			if tr["id"] == strings.TrimPrefix(path, "/triggers/") {
				tr["group_id"] = in["group_id"]
				answer(200, tr)
				return
			}
		}
		w.WriteHeader(404)
	case line == "GET /groups":
		answer(200, append([]setupObj{}, f.groups...))
	case line == "POST /groups":
		g := setupObj{"id": uuid.NewString(), "name": in["name"]}
		f.groups = append(f.groups, g)
		answer(201, g)
	case line == "GET /keys" && auth == "session":
		out := []setupObj{}
		for _, k := range f.keys {
			out = append(out, setupObj{"id": k.id, "name": "n", "scopes": k.scopes})
		}
		answer(200, out)
	case line == "POST /keys" && auth == "session":
		var scopes []string
		for _, s := range in["scopes"].([]any) {
			scopes = append(scopes, s.(string))
		}
		key := f.addKey(scopes...)
		if f.onCreate != nil {
			f.onCreate()
		}
		answer(201, setupObj{"id": key[:11], "key": key, "name": in["name"], "scopes": scopes})
	case r.Method == "DELETE" && strings.HasPrefix(path, "/keys/") && auth == "session":
		id := strings.TrimPrefix(path, "/keys/")
		f.keys = slices.DeleteFunc(f.keys, func(k setupKeyEntry) bool { return k.id == id })
		f.revoked = append(f.revoked, id)
		w.WriteHeader(204)
	case r.Method == "POST" && strings.HasSuffix(path, "/events") && auth == "key":
		w.WriteHeader(202)
	default:
		w.WriteHeader(404)
	}
}

func (f *setupAPI) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, l := range f.lines {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func (f *setupAPI) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, l := range f.lines {
		if !strings.HasPrefix(l, "GET ") {
			out = append(out, l)
		}
	}
	return out
}

type setupEnv struct {
	t    *testing.T
	api  *setupAPI
	home string
	// others are the other servers of the test.
	others []*setupAPI
	// outputs is everything every run printed.
	outputs strings.Builder
}

// newSetupEnv is a temporary home, logged in, with the fake API as endpoint of
// config.yaml.
func newSetupEnv(t *testing.T) *setupEnv {
	home, _ := hookEnv(t)
	resetFlagSet(hookSetupCmd)
	t.Cleanup(func() { resetFlagSet(hookSetupCmd) })
	for _, name := range []string{"OSTRA_API_KEY_FILE", "OSTRA_OUTPUT"} {
		t.Setenv(name, "")
	}
	t.Setenv("OSTRA_NO_VERSION_CHECK", "1")
	e := &setupEnv{t: t, api: newSetupAPI(t), home: home}
	e.write(".config/ostra/config.yaml", "endpoint: "+e.api.URL+"/api/v1\n")
	require.NoError(t, client.NewTokenStore(filepath.Join(home, ".config", "ostra", "auth.json")).Save(
		&client.Tokens{AccessToken: setupSession, RefreshToken: "r", ExpiresIn: 3600}))
	t.Cleanup(e.assertNoKeyLeak)
	return e
}

func (e *setupEnv) path(rel string) string { return filepath.Join(e.home, rel) }
func (e *setupEnv) keyFile() string        { return e.keyFileOf(e.api) }
func (e *setupEnv) keyName(f *setupAPI) string {
	sum := sha256.Sum256([]byte(f.URL))
	return "hook-codex-" + hex.EncodeToString(sum[:4]) + ".key"
}
func (e *setupEnv) keyFileOf(f *setupAPI) string { return e.path(".config/ostra/" + e.keyName(f)) }

func (e *setupEnv) write(rel, content string) {
	path := e.path(rel)
	require.NoError(e.t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(e.t, os.WriteFile(path, []byte(content), 0o600))
}

func (e *setupEnv) read(path string) string {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	require.NoError(e.t, err)
	return string(data)
}

// hooks is the codex section of hooks.json.
func (e *setupEnv) hooks() setupObj {
	var file struct {
		Agents map[string]setupObj `json:"agents"`
	}
	require.NoError(e.t, json.Unmarshal([]byte(e.read(e.path(".config/ostra/hooks.json"))), &file))
	return file.Agents["codex"]
}

func (e *setupEnv) run(args ...string) (code int, out, errOut string) {
	resetFlagSet(hookSetupCmd)
	resetRootFlags(e.t)
	code, out, errOut = runHook(e.t, "", args...)
	e.outputs.WriteString(out + errOut)
	return code, out, errOut
}

func (e *setupEnv) setup(args ...string) (code int, out, errOut string) {
	return e.run(append([]string{"hook", "setup", "codex"}, args...)...)
}

func (e *setupEnv) issued() []string {
	var keys []string
	for _, f := range append([]*setupAPI{e.api}, e.others...) {
		// A request the client gave up on may still be handled.
		f.mu.Lock()
		keys = append(keys, f.issued...)
		f.mu.Unlock()
	}
	return keys
}

// assertNoKeyLeak: a key is only ever in its key file.
func (e *setupEnv) assertNoKeyLeak() {
	_ = filepath.WalkDir(e.home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".key") || strings.HasPrefix(path, e.path("secrets")) {
			return nil
		}
		data, _ := os.ReadFile(path)
		for _, k := range e.issued() {
			assert.NotContains(e.t, string(data), k, path)
		}
		return nil
	})
	for _, k := range e.issued() {
		assert.NotContains(e.t, e.outputs.String(), k)
		assert.NotContains(e.t, e.outputs.String(), k[11:])
	}
}

func TestHookSetupThenTheHookSendsWithTheNewKey(t *testing.T) {
	e := newSetupEnv(t)
	code, out, errOut := e.setup("-o", "table")
	require.Equal(t, 0, code, out+errOut)
	assert.Contains(t, out, "Setup done.")
	assert.Contains(t, out, "does not install")

	require.Len(t, e.api.triggers, codexSlugs)
	require.Len(t, e.api.groups, 1)
	assert.Equal(t, "Codex", e.api.groups[0]["name"])
	for _, tr := range e.api.triggers {
		assert.Equal(t, e.api.groups[0]["id"], tr["group_id"])
	}
	require.Len(t, e.api.keys, 1)
	assert.ElementsMatch(t, []string{"trigger:read:*", "trigger:create:*", "trigger:hit:*"}, e.api.keys[0].scopes)
	assert.Equal(t, e.api.keys[0].key+"\n", e.read(e.keyFile()))
	assert.Equal(t, setupObj{"api_url": e.api.URL + "/api/v1", "api_key_file": "~/.config/ostra/" + e.keyName(e.api)},
		e.hooks(), "the key stays bound to its server")
	if runtime.GOOS != "windows" {
		for _, p := range []string{e.keyFile(), e.path(".config/ostra/hooks.json")} {
			info, err := os.Stat(p)
			require.NoError(t, err)
			assert.EqualValues(t, 0o600, info.Mode().Perm(), p)
		}
	}

	// The hook path: its cache is primed, it uses its key and never the session.
	from := len(e.api.lines)
	var jobs []detachSpec
	detachFn = func(spec detachSpec) error { jobs = append(jobs, spec); return nil }
	code, out, _ = runHook(t, `{"session_id":"s","source":"startup"}`, "hook", "codex", "SessionStart")
	assert.Equal(t, 0, code)
	assert.Empty(t, out, "nothing to warn about")
	require.Len(t, jobs, 1)
	runHook(t, string(jobs[0].Payload), jobs[0].Args...)
	require.Len(t, e.api.lines[from:], 1, "no request to resolve")
	assert.Contains(t, e.api.lines[from], "/events")
	assert.Equal(t, []string{"key"}, e.api.auths[from:])
}

func TestHookSetupTwiceChangesNothing(t *testing.T) {
	e := newSetupEnv(t)
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	hooks, key := e.read(e.path(".config/ostra/hooks.json")), e.read(e.keyFile())
	writes := len(e.api.writes())

	code, out, errOut := e.setup()
	assert.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "Nothing to change")
	assert.Len(t, e.api.writes(), writes)
	assert.Equal(t, hooks, e.read(e.path(".config/ostra/hooks.json")))
	assert.Equal(t, key, e.read(e.keyFile()))
}

func TestHookSetupNeedsALoginSession(t *testing.T) {
	for name, tt := range map[string]struct {
		args []string
		code int
		set  func(*setupEnv)
	}{
		"no session":   {nil, 2, func(e *setupEnv) { require.NoError(e.t, os.Remove(e.path(".config/ostra/auth.json"))) }},
		"api key flag": {[]string{"--api-key", "sk_other"}, 3, func(*setupEnv) {}},
		"api key env":  {nil, 3, func(e *setupEnv) { e.t.Setenv("OSTRA_API_KEY", "sk_other") }},
		"api key in config": {nil, 3, func(e *setupEnv) {
			e.write(".config/ostra/config.yaml", "endpoint: "+e.api.URL+"/api/v1\napi_key: sk_other\n")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			tt.set(e)
			args := append([]string{"hook", "setup", "codex"}, tt.args...)
			resetFlagSet(hookSetupCmd)
			// resetRootFlags would clear the variable of the case.
			code, out, errOut := runHook(t, "", args...)
			assert.Equal(t, tt.code, code)
			assert.Contains(t, out+errOut, "ostra login")
			assert.Empty(t, e.api.lines, "no request")
		})
	}
}

func TestHookSetupReportsItsErrors(t *testing.T) {
	e := newSetupEnv(t)
	for _, args := range [][]string{
		{"hook", "setup"},
		{"hook", "setup", "nobody"},
		{"hook", "setup", "codex", "--bogus"},
		{"--bogus", "hook", "setup", "codex"},
		{"hook", "setup", "codex", "-o", "csv"},
	} {
		code, out, errOut := e.run(args...)
		assert.NotEqual(t, 0, code, "%v", args)
		assert.NotEmpty(t, out+errOut, "%v", args)
	}
	assert.Empty(t, e.api.lines)
	assert.NotContains(t, hook.Agents(), "setup")
	for line, want := range map[string]bool{
		"hook setup codex": false, "-o json hook setup codex": false, "hook --group x setup codex": false,
		"hook codex setup": true, "hook nobody Stop": true, "hook --deliver": true, "hook": true,
	} {
		assert.Equal(t, want, agentHook(strings.Fields(line)), line)
	}
}

func TestHookSetupListFailureCreatesNothing(t *testing.T) {
	for name, tt := range map[string]struct {
		force string
		code  int
		exit  int
	}{
		"401": {"GET /triggers", 401, 2}, "403": {"GET /triggers", 403, 3}, "500": {"GET /triggers", 500, 1},
		"second page": {"second-page", 500, 1}, "groups": {"GET /groups", 403, 3},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			e.api.pageSize = 1
			e.api.triggers = []setupObj{{"id": uuid.NewString(), "slug": "a"}, {"id": uuid.NewString(), "slug": "b"}}
			e.api.force[tt.force] = tt.code
			code, _, errOut := e.setup()
			assert.Equal(t, tt.exit, code, errOut)
			assert.Contains(t, errOut, "nothing was created")
			assert.Empty(t, e.api.writes())
			assert.Empty(t, e.read(e.path(".config/ostra/hooks.json")))
			assert.Empty(t, e.read(e.keyFile()))
		})
	}
}

func TestHookSetupExistingTriggers(t *testing.T) {
	e := newSetupEnv(t)
	e.api.pageSize = 2
	mine, other := uuid.NewString(), uuid.NewString()
	e.api.groups = []setupObj{{"id": mine, "name": "codex"}}
	e.api.triggers = []setupObj{
		{"id": uuid.NewString(), "slug": "x", "name": "y"},
		{"id": uuid.NewString(), "slug": "codex-user-prompt", "name": "Prompts", "group_id": other},
		{"id": uuid.NewString(), "slug": "", "name": "codex-tool-use"},
	}
	code, out, errOut := e.setup("-o", "json")
	require.Equal(t, 0, code, errOut)
	assert.Len(t, e.api.triggers, 1+codexSlugs)
	assert.Len(t, e.api.groups, 1)
	assert.Equal(t, other, e.api.triggers[1]["group_id"], "never moved")
	assert.Equal(t, mine, e.api.triggers[2]["group_id"], "attached")

	var res struct {
		Data struct {
			Complete bool             `json:"complete"`
			Group    hook.SetupItem   `json:"group"`
			Triggers []hook.SetupItem `json:"triggers"`
			Key      hook.SetupKey    `json:"key"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &res), out)
	assert.True(t, res.Data.Complete)
	assert.Equal(t, "found", res.Data.Group.Status)
	assert.Equal(t, "created", res.Data.Key.Status)
	status := map[string]string{}
	for _, tr := range res.Data.Triggers {
		status[tr.Name] = tr.Status
	}
	assert.Equal(t, "left_alone", status["codex-user-prompt"])
	assert.Equal(t, "attached", status["codex-tool-use"])
	assert.Equal(t, "created", status["codex-compact"])
}

func TestHookSetupSlugTakenElsewhere(t *testing.T) {
	e := newSetupEnv(t)
	e.api.hidden["codex-compact"] = true
	code, out, _ := e.setup()
	assert.Equal(t, 5, code)
	assert.Contains(t, out, "slugs are unique")
	assert.Contains(t, out, "incomplete")
	assert.Len(t, e.api.triggers, codexSlugs-1)
	assert.Len(t, e.api.keys, 1, "the rest goes on")
}

func TestHookSetupCreateRefused(t *testing.T) {
	for _, status := range []int{401, 403} {
		e := newSetupEnv(t)
		e.api.force["POST /triggers"] = status
		code, out, _ := e.setup("--group", "")
		assert.Equal(t, client.MapExitCode(status), code)
		assert.Contains(t, out, "forced refusal")
	}
}

func TestHookSetupGroupFlag(t *testing.T) {
	e := newSetupEnv(t)
	code, _, errOut := e.setup("--group", "")
	require.Equal(t, 0, code, errOut)
	assert.Empty(t, e.api.groups)
	assert.Zero(t, e.api.count("GET /groups"))
	assert.Equal(t, "", e.hooks()["group"])

	// Remembered.
	code, out, _ := e.setup()
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "Nothing to change")
	assert.Empty(t, e.api.groups)

	code, _, _ = e.setup("--group", "Agents")
	assert.Equal(t, 0, code)
	require.Len(t, e.api.groups, 1)
	assert.Equal(t, "Agents", e.hooks()["group"])
	assert.Equal(t, codexSlugs, e.api.count("PATCH"))
}

func TestHookSetupKeepsHooksJSON(t *testing.T) {
	e := newSetupEnv(t)
	e.write(".config/ostra/hooks.json",
		`{"mine":{"a":1,"big":12345678901234567},"user":"off","agents":{"other":{"x":[1,2]},"codex":{"later":"<b>&"}}}`)
	code, _, errOut := e.setup()
	require.Equal(t, 0, code, errOut)
	got := e.read(e.path(".config/ostra/hooks.json"))
	assert.Contains(t, got, "12345678901234567")
	assert.Contains(t, got, `"<b>&"`)
	var file setupObj
	require.NoError(t, json.Unmarshal([]byte(got), &file))
	assert.Equal(t, "off", file["user"])
	agents := file["agents"].(setupObj)
	assert.Equal(t, setupObj{"x": []any{1.0, 2.0}}, agents["other"])
	assert.Equal(t, "<b>&", e.hooks()["later"])
	assert.NotEmpty(t, e.hooks()["api_key_file"])
}

func TestHookSetupLinkedHooksJSONStaysALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	e := newSetupEnv(t)
	e.write("dotfiles/hooks.json", `{}`)
	require.NoError(t, os.Symlink(e.path("dotfiles/hooks.json"), e.path(".config/ostra/hooks.json")))
	code, _, errOut := e.setup()
	require.Equal(t, 0, code, errOut)
	info, err := os.Lstat(e.path(".config/ostra/hooks.json"))
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink)
	assert.Contains(t, e.read(e.path("dotfiles/hooks.json")), "api_key_file")
}

func TestHookSetupMalformedHooksJSON(t *testing.T) {
	for _, content := range []string{"{", "[]", `{"agents":1}`, `{"agents":{"codex":"x"}}`, `{"api_url":1}`, `{"group":1}`} {
		e := newSetupEnv(t)
		e.write(".config/ostra/hooks.json", content)
		code, _, errOut := e.setup()
		assert.Equal(t, 1, code, content)
		assert.Contains(t, errOut, "hooks.json", content)
		assert.Equal(t, content, e.read(e.path(".config/ostra/hooks.json")))
		assert.Empty(t, e.api.writes(), content)
	}
}

func TestHookSetupAPIURL(t *testing.T) {
	t.Run("written when the hook would use another endpoint", func(t *testing.T) {
		e := newSetupEnv(t)
		e.write(".config/ostra/config.yaml", "endpoint: http://127.0.0.1:1/api/v1\n")
		code, _, errOut := e.setup("--endpoint", e.api.URL+"/api/v1")
		require.Equal(t, 0, code, errOut)
		assert.Equal(t, e.api.URL+"/api/v1", e.hooks()["api_url"])
	})
	t.Run("an explicit one is not changed by accident", func(t *testing.T) {
		e := newSetupEnv(t)
		e.write(".config/ostra/hooks.json", `{"api_url":"https://other.example"}`)
		code, _, errOut := e.setup()
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "--endpoint")
		assert.Empty(t, e.api.lines)
	})
	t.Run("--endpoint changes it, without sending the old key there", func(t *testing.T) {
		e := newSetupEnv(t)
		e.write(".config/ostra/hooks.json", `{"api_url":"https://other.example","api_key_file":"hook-codex.key"}`)
		e.write(".config/ostra/hook-codex.key", "sk_oldoldoldoldold\n")
		code, _, errOut := e.setup("--endpoint", e.api.URL+"/api/v1")
		require.Equal(t, 0, code, errOut)
		assert.NotContains(t, e.api.auths, "key")
		assert.Equal(t, e.api.keys[0].key+"\n", e.read(e.keyFile()))
		assert.Equal(t, "sk_oldoldoldoldold\n", e.read(e.path(".config/ostra/hook-codex.key")), "left in place")
		assert.Equal(t, "~/.config/ostra/"+e.keyName(e.api), e.hooks()["api_key_file"])
		assert.Equal(t, e.api.URL+"/api/v1", e.hooks()["api_url"])
	})
}

func TestHookSetupCurrentKey(t *testing.T) {
	all := []string{"trigger:read:*", "trigger:create:*", "trigger:hit:*"}
	foreign := func(e *setupEnv, key string) {
		e.write("secrets/k", key+"\n")
		e.write(".config/ostra/hooks.json", `{"api_key_file":"~/secrets/k"}`)
	}
	ours := func(e *setupEnv, key string) { e.write(".config/ostra/"+e.keyName(e.api), key+"\n") }

	for name, tt := range map[string]struct {
		arrange func(*setupEnv)
		exit    int
		created bool
		status  string
	}{
		"ours works":   {func(e *setupEnv) { ours(e, e.api.addKey(all...)) }, 0, false, "kept"},
		"broad works":  {func(e *setupEnv) { ours(e, e.api.addKey("trigger:manage:*")) }, 0, false, "kept"},
		"ours unknown": {func(e *setupEnv) { ours(e, "sk_unknownunknown") }, 0, true, "created"},
		"ours scopes":  {func(e *setupEnv) { ours(e, e.api.addKey("trigger:read:*", "trigger:hit:*")) }, 0, true, "created"},
		"ours no read": {func(e *setupEnv) {
			ours(e, e.api.addKey("trigger:hit:*"))
			e.api.force["key:GET /triggers"] = 403
		}, 0, true, "created"},
		"ours empty":      {func(e *setupEnv) { ours(e, "") }, 0, true, "created"},
		"foreign works":   {func(e *setupEnv) { foreign(e, e.api.addKey(all...)) }, 0, false, "kept"},
		"foreign refused": {func(e *setupEnv) { foreign(e, "sk_unknownunknown") }, 2, false, "failed"},
		"foreign scopes":  {func(e *setupEnv) { foreign(e, e.api.addKey("trigger:read:*")) }, 3, false, "failed"},
		"foreign missing": {func(e *setupEnv) {
			e.write(".config/ostra/hooks.json", `{"api_key_file":"~/secrets/absent"}`)
		}, 1, false, "failed"},
		"directory": {func(e *setupEnv) {
			require.NoError(e.t, os.MkdirAll(e.keyFile(), 0o700))
		}, 1, false, "failed"},
		"symlink that works": {func(e *setupEnv) {
			e.write("secrets/k", e.api.addKey(all...))
			require.NoError(e.t, os.Symlink(e.path("secrets/k"), e.keyFile()))
		}, 0, false, "kept"},
		"symlink refused": {func(e *setupEnv) {
			e.write("secrets/k", "sk_unknownunknown")
			require.NoError(e.t, os.Symlink(e.path("secrets/k"), e.keyFile()))
		}, 2, false, "failed"},
		"dangling symlink": {func(e *setupEnv) {
			require.NoError(e.t, os.Symlink(e.path("secrets/none"), e.keyFile()))
		}, 1, false, "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(name, "symlink") && runtime.GOOS == "windows" {
				t.Skip("symlinks")
			}
			e := newSetupEnv(t)
			tt.arrange(e)
			before := e.read(e.path("secrets/k"))
			code, out, errOut := e.setup("-o", "json")
			assert.Equal(t, tt.exit, code, out+errOut)
			assert.Contains(t, out, `"status": "`+tt.status+`"`)
			assert.Equal(t, tt.created, e.api.count("POST /keys") == 1, out)
			assert.Equal(t, before, e.read(e.path("secrets/k")), "a managed file is never written")
			assert.Len(t, e.api.triggers, codexSlugs, "the rest goes on")
		})
	}
}

func TestHookSetupUnprovenKeyStops(t *testing.T) {
	for name, tt := range map[string]struct {
		force string
		code  int
		exit  int
	}{
		"server error": {"key:GET /triggers", 500, 1},
		"rate limited": {"key:GET /triggers", 429, 6},
		"keys list":    {"GET /keys", 500, 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			key := e.api.addKey("trigger:read:*", "trigger:create:*", "trigger:hit:*")
			e.write(".config/ostra/"+e.keyName(e.api), key+"\n")
			e.api.force[tt.force] = tt.code
			code, _, errOut := e.setup()
			assert.Equal(t, tt.exit, code, errOut)
			assert.Contains(t, errOut, "nothing was changed")
			assert.Empty(t, e.api.writes())
			assert.Equal(t, key+"\n", e.read(e.keyFile()))
		})
	}
}

func TestHookSetupKeyNotStoredIsRevoked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks and modes")
	}
	// A directory appears where the key goes, between the checks and the write.
	block := func(e *setupEnv) {
		e.api.onCreate = func() { _ = os.MkdirAll(e.keyFile(), 0o700) }
	}
	t.Run("revoked", func(t *testing.T) {
		e := newSetupEnv(t)
		block(e)
		code, out, _ := e.setup()
		assert.Equal(t, 1, code)
		assert.Contains(t, out, "was revoked")
		require.Len(t, e.api.revoked, 1)
		assert.Empty(t, e.api.keys)
	})
	t.Run("revocation fails", func(t *testing.T) {
		e := newSetupEnv(t)
		block(e)
		e.api.force["DELETE /keys"] = 500
		code, out, _ := e.setup()
		assert.Equal(t, 1, code)
		require.Len(t, e.api.keys, 1)
		assert.Contains(t, out, "ostra api-keys revoke "+e.api.keys[0].id)
	})
}

func TestHookSetupUnwritableConfigRevokesTheKey(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory that cannot be written")
	}
	e := newSetupEnv(t)
	e.write("locked/hooks.json", `{}`)
	require.NoError(t, os.Chmod(e.path("locked"), 0o500))
	t.Cleanup(func() { _ = os.Chmod(e.path("locked"), 0o700) })
	t.Setenv("OSTRA_HOOK_CONFIG", e.path("locked/hooks.json"))
	code, out, _ := e.setup()
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "was revoked")
	require.Len(t, e.api.revoked, 1)
	assert.Empty(t, e.api.keys)
	assert.Empty(t, e.read(e.keyFile()))
	assert.Equal(t, "{}", e.read(e.path("locked/hooks.json")))
}

func TestHookSetupKeyRefused(t *testing.T) {
	for _, status := range []int{401, 403, 409} {
		e := newSetupEnv(t)
		e.api.force["POST /keys"] = status
		code, out, _ := e.setup()
		assert.Equal(t, client.MapExitCode(status), code, out)
		assert.Contains(t, out, fmt.Sprintf("HTTP %d", status))
		assert.Empty(t, e.read(e.keyFile()))
	}
}

func TestHookSetupDryRunOnlyReads(t *testing.T) {
	e := newSetupEnv(t)
	code, out, errOut := e.setup("--dry-run", "--group", "Mine", "-o", "table")
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "would create")
	assert.Contains(t, out, "nothing was changed")
	assert.Empty(t, e.api.writes())
	assert.Empty(t, e.read(e.path(".config/ostra/hooks.json")))
	assert.Empty(t, e.read(e.keyFile()))
	assert.NoDirExists(t, e.path(".cache/ostra/hook"))
}
