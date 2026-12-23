package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
)

var hookScopes = []string{"trigger:read:*", "trigger:create:*", "trigger:hit:*"}

const hooksJSON = ".config/ostra/hooks.json"

func (e *setupEnv) other() *setupAPI {
	f := newSetupAPI(e.t)
	e.others = append(e.others, f)
	return f
}

func (e *setupEnv) useConfigEndpoint(f *setupAPI) {
	e.write(".config/ostra/config.yaml", "endpoint: "+f.URL+"/api/v1\n")
}

// sendHookEvent runs one event of the hook, its delivery included.
func (e *setupEnv) sendHookEvent() {
	var jobs []detachSpec
	prev := detachFn
	defer func() { detachFn = prev }()
	detachFn = func(spec detachSpec) error { jobs = append(jobs, spec); return nil }
	code, _, _ := runHook(e.t, `{"session_id":"s","turn_id":"t"}`, "hook", "codex", "UserPromptSubmit")
	require.Equal(e.t, 0, code)
	require.Len(e.t, jobs, 1)
	runHook(e.t, string(jobs[0].Payload), jobs[0].Args...)
}

// assertOwnKeysOnly: a server never received a key it did not issue.
func assertOwnKeysOnly(t *testing.T, servers ...*setupAPI) {
	t.Helper()
	for i, f := range servers {
		f.mu.Lock()
		for _, k := range f.got {
			assert.Contains(t, f.issued, k, "server %d received the key of another one", i)
		}
		f.mu.Unlock()
	}
}

func TestHookSetupKeyStaysWithItsServer(t *testing.T) {
	e := newSetupEnv(t)
	a, b := e.api, e.other()
	code, out, errOut := e.setup()
	require.Equal(t, 0, code, out+errOut)
	hooks := e.read(e.path(hooksJSON))

	code, out, errOut = e.setup("--endpoint", b.URL+"/api/v1", "--dry-run")
	assert.Equal(t, 0, code, out+errOut)

	t.Setenv("OSTRA_ENDPOINT", b.URL+"/api/v1")
	code, _, errOut = runSetupKeepingEnv(e)
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "--endpoint")
	e.sendHookEvent()

	t.Setenv("OSTRA_ENDPOINT", "")
	e.useConfigEndpoint(b)
	for _, args := range [][]string{nil, {"--dry-run"}} {
		code, _, errOut = e.setup(args...)
		assert.Equal(t, 1, code, "%v", args)
		assert.Contains(t, errOut, "--endpoint", "%v", args)
	}
	e.sendHookEvent()

	assert.Equal(t, hooks, e.read(e.path(hooksJSON)))
	assert.Empty(t, b.got)
	assert.Empty(t, b.writes())
	assert.Equal(t, 2, a.count("POST /triggers/"), "the events still go to the first server")
	assertOwnKeysOnly(t, a, b)
}

// runSetupKeepingEnv runs setup without clearing the environment of the case.
func runSetupKeepingEnv(e *setupEnv, args ...string) (int, string, string) {
	resetFlagSet(hookSetupCmd)
	resetFlagSet(rootCmd)
	flagEndpoint = ""
	code, out, errOut := runHook(e.t, "", append([]string{"hook", "setup", "codex"}, args...)...)
	e.outputs.WriteString(out + errOut)
	return code, out, errOut
}

func TestHookSetupMovesToAnotherServerAndBack(t *testing.T) {
	e := newSetupEnv(t)
	a, b := e.api, e.other()
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	keyA := e.read(e.keyFileOf(a))

	code, out, errOut := e.setup("--endpoint", b.URL+"/api/v1", "-o", "table")
	require.Equal(t, 0, code, out+errOut)
	require.Len(t, b.keys, 1)
	assert.Equal(t, b.keys[0].key+"\n", e.read(e.keyFileOf(b)))
	assert.Equal(t, keyA, e.read(e.keyFileOf(a)))
	assert.Equal(t, b.URL+"/api/v1", e.hooks()["api_url"])
	assert.Equal(t, "~/.config/ostra/"+e.keyName(b), e.hooks()["api_key_file"])
	assert.Contains(t, out, "ostra api-keys revoke "+a.keys[0].id+" --endpoint "+a.URL+"/api/v1")
	e.sendHookEvent()

	code, out, errOut = e.setup("--endpoint", a.URL+"/api/v1")
	require.Equal(t, 0, code, out+errOut)
	assert.Equal(t, 1, a.count("POST /keys"), "the key made for that server is used again")
	assert.Equal(t, keyA, e.read(e.keyFileOf(a)))
	assert.Equal(t, a.URL+"/api/v1", e.hooks()["api_url"])
	e.sendHookEvent()
	assertOwnKeysOnly(t, a, b)
}

// A move stopped between the key file and hooks.json.
func TestHookSetupInterruptedMove(t *testing.T) {
	e := newSetupEnv(t)
	a, b := e.api, e.other()
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	e.write(".config/ostra/"+e.keyName(b), b.addKey(hookScopes...)+"\n")
	e.sendHookEvent()

	code, out, errOut := e.setup("--endpoint", b.URL+"/api/v1")
	require.Equal(t, 0, code, out+errOut)
	assert.Zero(t, b.count("POST /keys"))
	assert.Equal(t, "~/.config/ostra/"+e.keyName(b), e.hooks()["api_key_file"])
	e.sendHookEvent()
	assertOwnKeysOnly(t, a, b)
}

func TestHookSetupBlockedMoveLeavesHooksJSON(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("symlinks and modes")
	}
	for name, block := range map[string]func(e *setupEnv, b *setupAPI){
		"key refused": func(_ *setupEnv, b *setupAPI) { b.force["POST /keys"] = 500 },
		"key not stored": func(e *setupEnv, b *setupAPI) {
			b.onCreate = func() { _ = os.MkdirAll(e.keyFileOf(b), 0o700) }
		},
		"a directory there": func(e *setupEnv, b *setupAPI) {
			require.NoError(e.t, os.MkdirAll(e.keyFileOf(b), 0o700))
		},
		"managed key file": func(e *setupEnv, _ *setupAPI) {
			e.write("secrets/k", e.read(e.keyFile()))
			e.write(hooksJSON, `{"api_url":"`+e.api.URL+`","api_key_file":"~/secrets/k"}`)
		},
		"unwritable hooks.json": func(e *setupEnv, _ *setupAPI) {
			e.write("locked/hooks.json", e.read(e.path(hooksJSON)))
			require.NoError(e.t, os.Chmod(e.path("locked"), 0o500))
			e.t.Cleanup(func() { _ = os.Chmod(e.path("locked"), 0o700) })
			require.NoError(e.t, os.Remove(e.path(hooksJSON)))
			require.NoError(e.t, os.Symlink(e.path("locked/hooks.json"), e.path(hooksJSON)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			a, b := e.api, e.other()
			code, _, _ := e.setup("--group", "")
			require.Equal(t, 0, code)
			block(e, b)
			hooks := e.read(e.path(hooksJSON))

			code, out, _ := e.setup("--endpoint", b.URL+"/api/v1", "--group", "Moved", "-o", "table")
			assert.Equal(t, 1, code, out)
			assert.Equal(t, hooks, e.read(e.path(hooksJSON)))
			assert.NotContains(t, out, "previous key")
			assert.Empty(t, b.keys, "no orphan key")
			e.sendHookEvent()
			assert.Equal(t, 1, a.count("POST /triggers/"), "the hook still works")
			assertOwnKeysOnly(t, a, b)
		})
	}
}

// A hooks.json written by hand names no api_url.
func TestHookSetupKeyWithoutAPIURL(t *testing.T) {
	arrange := func(t *testing.T) (*setupEnv, *setupAPI) {
		e := newSetupEnv(t)
		e.write("secrets/k", e.api.addKey(hookScopes...)+"\n")
		e.write(hooksJSON, `{"api_key_file":"~/secrets/k"}`)
		return e, e.other()
	}

	t.Run("recorded once proven", func(t *testing.T) {
		e, _ := arrange(t)
		code, out, errOut := e.setup()
		require.Equal(t, 0, code, out+errOut)
		assert.Equal(t, e.api.URL+"/api/v1", e.hooks()["api_url"])
		assert.Equal(t, "~/secrets/k", e.hooks()["api_key_file"])
		assert.Zero(t, e.api.count("POST /keys"))
	})
	t.Run("the environment names another server", func(t *testing.T) {
		e, b := arrange(t)
		t.Setenv("OSTRA_ENDPOINT", b.URL+"/api/v1")
		code, _, errOut := runSetupKeepingEnv(e)
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "--endpoint")
		assert.Empty(t, b.lines)
		assert.Equal(t, `{"api_key_file":"~/secrets/k"}`, e.read(e.path(hooksJSON)))
	})
	t.Run("the server is unknown", func(t *testing.T) {
		e, b := arrange(t)
		e.write(".config/ostra/config.yaml", "output: json\n")
		t.Setenv("OSTRA_ENDPOINT", b.URL+"/api/v1")
		for _, args := range [][]string{nil, {"--dry-run"}} {
			code, _, errOut := runSetupKeepingEnv(e, args...)
			assert.Equal(t, 1, code, "%v", args)
			assert.Contains(t, errOut, "api_url", "%v", args)
		}
		assert.Empty(t, b.lines)
		assert.Equal(t, `{"api_key_file":"~/secrets/k"}`, e.read(e.path(hooksJSON)))
	})
	t.Run("the server is unknown, --endpoint never sends the old key", func(t *testing.T) {
		e := newSetupEnv(t)
		b := e.other()
		e.write(".config/ostra/config.yaml", "output: json\n")
		e.write(".config/ostra/hook-codex.key", e.api.addKey(hookScopes...)+"\n")
		e.write(hooksJSON, `{"api_key_file":"hook-codex.key"}`)
		code, out, errOut := e.setup("--endpoint", b.URL+"/api/v1")
		require.Equal(t, 0, code, out+errOut)
		assert.Equal(t, b.URL+"/api/v1", e.hooks()["api_url"])
		assert.Contains(t, out, "made for an unknown server")
		assertOwnKeysOnly(t, e.api, b)
	})
	t.Run("a key file of setup for another server", func(t *testing.T) {
		e := newSetupEnv(t)
		a, b := e.api, e.other()
		code, _, _ := e.setup()
		require.Equal(t, 0, code)
		e.write(hooksJSON, `{"api_key_file":"`+e.keyName(a)+`"}`)
		e.useConfigEndpoint(b)
		code, _, errOut := e.setup()
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "--endpoint")
		assert.Empty(t, b.lines)
	})
}

func TestHookSetupHookKeyVariableBlocksAMove(t *testing.T) {
	e := newSetupEnv(t)
	b := e.other()
	t.Setenv("OSTRA_HOOK_API_KEY", e.api.addKey(hookScopes...))
	code, _, errOut := e.setup()
	require.Equal(t, 0, code, errOut)
	hooks := e.read(e.path(hooksJSON))

	code, _, errOut = e.setup("--endpoint", b.URL+"/api/v1")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "OSTRA_HOOK_API_KEY")
	assert.Empty(t, b.lines)
	assert.Equal(t, hooks, e.read(e.path(hooksJSON)))
}

func TestHookSetupSameServerWrittenAnotherWay(t *testing.T) {
	e := newSetupEnv(t)
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	spelled := strings.Replace(e.api.URL, "http://", "HTTP://", 1) + "/"
	content := `{"api_url":"` + spelled + `","api_key_file":"` + e.keyName(e.api) + `"}`
	e.write(hooksJSON, content)

	code, out, errOut := e.setup()
	assert.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "Nothing to change")
	assert.Equal(t, content, e.read(e.path(hooksJSON)))
}

func TestHookSetupProbeUnreachableStops(t *testing.T) {
	for name, tt := range map[string]struct {
		arrange func(*setupAPI)
		args    []string
		exit    int
	}{
		"connection refused": {func(f *setupAPI) {
			// The lists are answered, then nothing listens anymore.
			f.after["GET /groups"] = func() {
				f.Config.SetKeepAlivesEnabled(false)
				_ = f.Listener.Close()
			}
		}, nil, 1},
		"timeout": {func(f *setupAPI) {
			f.delay["key:GET /triggers"] = time.Second
		}, []string{"--timeout", "300ms"}, client.ExitTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			key := e.api.addKey(hookScopes...)
			e.write(".config/ostra/"+e.keyName(e.api), key+"\n")
			tt.arrange(e.api)
			code, _, errOut := e.setup(tt.args...)
			assert.Equal(t, tt.exit, code, errOut)
			assert.Contains(t, errOut, "cannot test the current API key, nothing was changed")
			assert.Empty(t, e.api.writes())
			assert.Equal(t, key+"\n", e.read(e.keyFile()))
			assert.Empty(t, e.read(e.path(hooksJSON)))
			if name == "connection refused" {
				_, err := net.Dial("tcp", strings.TrimPrefix(e.api.URL, "http://"))
				assert.Error(t, err)
			}
		})
	}
}

func TestHookSetupTimeoutAfterTheLists(t *testing.T) {
	for _, what := range []string{"POST /triggers", "POST /groups", "POST /keys"} {
		t.Run(what, func(t *testing.T) {
			e := newSetupEnv(t)
			e.api.delay[what] = 400 * time.Millisecond
			code, out, errOut := e.setup("--timeout", "200ms")
			assert.Equal(t, client.ExitTimeout, code, out+errOut)
			if what == "POST /keys" {
				assert.Contains(t, out, "ostra api-keys list")
			}
		})
	}
}

func TestHookSetupGatewayErrorOnKeyCreation(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusGatewayTimeout} {
		e := newSetupEnv(t)
		e.api.force["POST /keys"] = status
		code, out, _ := e.setup()
		assert.Equal(t, 1, code)
		assert.Contains(t, out, "may have been created")
		assert.Contains(t, out, "ostra api-keys list")
	}
}

func TestHookSetupDanglingHooksJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	e := newSetupEnv(t)
	require.NoError(t, os.Symlink(e.path("secrets/none"), e.path(hooksJSON)))
	code, _, errOut := e.setup()
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "link to a missing file")
	assert.NotContains(t, errOut, "too large")
	assert.Empty(t, e.api.writes())
}

// A link appears where the key goes: it is neither followed nor replaced.
func TestHookSetupKeyNotWrittenOverALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	e := newSetupEnv(t)
	e.write("secrets/k", "untouched\n")
	e.api.onCreate = func() { _ = os.Symlink(e.path("secrets/k"), e.keyFile()) }
	code, out, _ := e.setup()
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "was revoked")
	info, err := os.Lstat(e.keyFile())
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink)
	assert.Equal(t, "untouched\n", e.read(e.path("secrets/k")))
}

func TestHookSetupDryRunWritesNoCache(t *testing.T) {
	e := newSetupEnv(t)
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	require.NoError(t, os.RemoveAll(e.path(".cache")))
	code, out, errOut := e.setup("--dry-run", "-o", "json")
	require.Equal(t, 0, code, errOut)
	assert.True(t, json.Valid([]byte(out)))
	assert.NoDirExists(t, e.path(".cache/ostra/hook"))
}

func TestHookSetupPlanTriggerLimit(t *testing.T) {
	e := newSetupEnv(t)
	e.api.limit = 5
	code, out, _ := e.setup("-o", "table")
	assert.Equal(t, 3, code)
	assert.Equal(t, codexSlugs-5, strings.Count(out, "HTTP 403: trigger limit reached for your plan"), out)
	assert.Len(t, e.api.triggers, 5)
	assert.Len(t, e.api.keys, 1)
}

// Filling a managed file with the key of the new server would send it to the old one.
func TestHookSetupManagedKeyFileMoveAdvice(t *testing.T) {
	e := newSetupEnv(t)
	b := e.other()
	e.write("secrets/k", e.api.addKey(hookScopes...)+"\n")
	e.write(hooksJSON, `{"api_url":"`+e.api.URL+`","api_key_file":"~/secrets/k"}`)
	code, out, _ := e.setup("--endpoint", b.URL+"/api/v1", "-o", "table")
	assert.Equal(t, 1, code)
	assert.NotContains(t, out, "put a valid key in it")
	assert.Contains(t, out, `remove "api_key_file"`)
}

// A key of the file of this server that does not do is replaced, and mentioned.
func TestHookSetupReplacedKeyOfTheServerFileIsMentioned(t *testing.T) {
	e := newSetupEnv(t)
	b := e.other()
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	old := b.addKey("trigger:read:*")
	e.write(".config/ostra/"+e.keyName(b), old+"\n")

	code, out, errOut := e.setup("--endpoint", b.URL+"/api/v1", "-o", "table")
	require.Equal(t, 0, code, out+errOut)
	assert.Contains(t, out, "ostra api-keys revoke "+old[:11]+" --endpoint "+b.URL+"/api/v1")
	assert.Contains(t, out, "ostra api-keys revoke "+e.api.keys[0].id+" --endpoint "+e.api.URL+"/api/v1")
}

// The hook adds /api/v1 to api_url: another path would be lost in hooks.json.
func TestHookSetupEndpointTheHookCannotName(t *testing.T) {
	e := newSetupEnv(t)
	code, _, errOut := e.setup("--endpoint", e.api.URL+"/proxy")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "/api/v1")
	assert.Empty(t, e.api.lines)
}
