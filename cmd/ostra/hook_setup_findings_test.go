package main

import (
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/faillog"
)

// hookEvent runs one event of the hook and whatever it detaches.
func (e *setupEnv) hookEvent(session, event string) string {
	var jobs []detachSpec
	prev := detachFn
	defer func() { detachFn = prev }()
	detachFn = func(spec detachSpec) error { jobs = append(jobs, spec); return nil }
	code, out, errOut := runHook(e.t, `{"session_id":"`+session+`","turn_id":"t","source":"startup"}`, "hook", "codex", event)
	require.Equal(e.t, 0, code)
	for _, job := range jobs {
		runHook(e.t, string(job.Payload), job.Args...)
	}
	e.outputs.WriteString(out + errOut)
	return out
}

func (f *setupAPI) received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

// api_url of hooks.json edited by hand, the key file of setup left as it was.
func TestHookKeyOfAnotherServerIsNotSent(t *testing.T) {
	e := newSetupEnv(t)
	a, b := e.api, e.other()
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	e.write(hooksJSON, `{"api_url":"`+b.URL+`","api_key_file":"~/.config/ostra/`+e.keyName(a)+`"}`)

	e.hookEvent("s1", "UserPromptSubmit")
	out := e.hookEvent("s1", "SessionStart")
	assert.Empty(t, b.received())
	assert.Contains(t, out, "not sent")
	assert.Contains(t, out, "ostra hook setup codex --endpoint "+b.URL+"/api/v1")
	assert.Contains(t, out, "new key")

	code, stdout, errOut := e.setup("--endpoint", b.URL+"/api/v1")
	require.Equal(t, 0, code, stdout+errOut)
	require.Len(t, b.keys, 1)
	e.hookEvent("s2", "UserPromptSubmit")
	assert.Empty(t, e.hookEvent("s2", "SessionStart"))
	assert.NotEmpty(t, b.received())
	assertOwnKeysOnly(t, a, b)
}

// A server that was only renamed: the way the warning names ends in a hook that sends.
func TestHookSetupRenamedServer(t *testing.T) {
	e := newSetupEnv(t)
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	renamed := strings.Replace(e.api.URL, "127.0.0.1", "localhost", 1) + "/api/v1"
	e.write(hooksJSON, `{"api_url":"`+renamed+`","api_key_file":"~/.config/ostra/`+e.keyName(e.api)+`"}`)
	assert.Contains(t, e.hookEvent("s1", "SessionStart"), "ostra hook setup codex --endpoint "+renamed)

	code, out, errOut := e.setup("--endpoint", renamed)
	require.Equal(t, 0, code, out+errOut)
	from := e.api.count("POST /triggers/")
	e.hookEvent("s2", "UserPromptSubmit")
	assert.Equal(t, from+1, e.api.count("POST /triggers/"))
	assert.Empty(t, e.hookEvent("s2", "SessionStart"))
}

func TestHookKeyLinkedToAnotherServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	for name, link := range map[string]func(e *setupEnv, from, to string){
		"direct": func(e *setupEnv, from, to string) { require.NoError(e.t, os.Symlink(to, from)) },
		"chain": func(e *setupEnv, from, to string) {
			e.write("secrets/keep", "")
			require.NoError(e.t, os.Symlink(to, e.path("secrets/mid")))
			require.NoError(e.t, os.Symlink(e.path("secrets/mid"), from))
		},
		"relative": func(e *setupEnv, from, _ string) {
			require.NoError(e.t, os.Symlink(e.keyName(e.api), from))
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			a, b := e.api, e.other()
			code, _, _ := e.setup()
			require.Equal(t, 0, code)
			link(e, e.keyFileOf(b), e.keyFileOf(a))

			code, out, errOut := e.setup("--endpoint", b.URL+"/api/v1", "-o", "table")
			assert.Equal(t, 1, code, out+errOut)
			assert.Contains(t, out, "another server")
			assert.Empty(t, b.received())

			e.write(hooksJSON, `{"api_url":"`+b.URL+`","api_key_file":"~/.config/ostra/`+e.keyName(b)+`"}`)
			e.hookEvent("s1", "UserPromptSubmit")
			out = e.hookEvent("s1", "SessionStart")
			assert.Contains(t, out, "another server")
			assert.Contains(t, out, "Remove that link")
			assert.NotContains(t, out, "restore")
			assert.Contains(t, out, "ostra hook setup codex --endpoint "+b.URL+"/api/v1")
			assert.Empty(t, b.received())

			// What the warning says ends in a hook that sends.
			require.NoError(t, os.Remove(e.keyFileOf(b)))
			code, out, errOut = e.setup("--endpoint", b.URL+"/api/v1")
			require.Equal(t, 0, code, out+errOut)
			e.hookEvent("s2", "UserPromptSubmit")
			assert.NotEmpty(t, b.received())
			assertOwnKeysOnly(t, a, b)
		})
	}
}

// A key file of this server kept elsewhere under the same name still works.
func TestHookKeyLinkedToTheSameServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	e := newSetupEnv(t)
	e.write("secrets/"+e.keyName(e.api), e.api.addKey(hookScopes...)+"\n")
	require.NoError(t, os.Symlink(e.path("secrets/"+e.keyName(e.api)), e.keyFile()))
	code, out, errOut := e.setup()
	require.Equal(t, 0, code, out+errOut)
	assert.Zero(t, e.api.count("POST /keys"))
	e.hookEvent("s1", "UserPromptSubmit")
	assert.Equal(t, 1, e.api.count("POST /triggers/"))
	assert.Empty(t, e.hookEvent("s1", "SessionStart"))
}

func TestHookSetupOneAtATime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no file lock")
	}
	e := newSetupEnv(t)
	lock := e.path(".config/ostra/hook-setup.lock")
	unlock, ok, err := faillog.TryLock(lock)
	require.NoError(t, err)
	require.True(t, ok)

	code, _, errOut := e.setup()
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, "another `ostra hook setup` is running")
	assert.Empty(t, e.api.lines)

	code, out, errOut := e.setup("--dry-run")
	assert.Equal(t, 0, code, out+errOut)
	unlock()

	held := false
	e.api.onCreate = func() {
		again, ok, _ := faillog.TryLock(lock)
		if held = !ok; ok {
			again()
		}
	}
	code, out, errOut = e.setup()
	require.Equal(t, 0, code, out+errOut)
	assert.True(t, held, "locked while the key is created")
	code, out, errOut = e.setup()
	assert.Equal(t, 0, code, "no stale lock: "+out+errOut)
}

func TestHookSetupSharedTrigger(t *testing.T) {
	e := newSetupEnv(t)
	shared := uuid.NewString()
	e.api.triggers = []setupObj{{"id": shared, "slug": "codex-compact", "name": "codex-compact", "shared": true}}

	code, out, errOut := e.setup("-o", "table")
	assert.Equal(t, 1, code, out+errOut)
	assert.Regexp(t, `codex-compact\s.*shared`, out)
	assert.Contains(t, out, "slugs are unique")
	assert.Contains(t, out, "hit")
	assert.NotContains(t, out, "Setup done.")
	assert.Zero(t, e.api.count("PATCH"), "never attached")
	assert.Nil(t, e.api.triggers[0]["group_id"])
	assert.Len(t, e.api.triggers, codexSlugs, "the rest goes on")
	assert.Len(t, e.api.keys, 1)

	code, out, errOut = e.setup("-o", "json")
	assert.Equal(t, 1, code, errOut)
	assert.Contains(t, out, `"complete": false`)
	assert.Contains(t, out, `"status": "shared"`)
	assert.NotContains(t, out, "Nothing to change")

	code, out, _ = e.setup("--dry-run", "-q")
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "shared")
}

// A shared trigger alone does not make a group appear.
func TestHookSetupSharedTriggerNeedsNoGroup(t *testing.T) {
	e := newSetupEnv(t)
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	e.api.groups = nil
	e.api.triggers[0]["shared"] = true
	delete(e.api.triggers[0], "group_id")
	e.setup()
	assert.Empty(t, e.api.groups)
}

func TestHookSessionStartTellsTheTriggerLimit(t *testing.T) {
	for name, tt := range map[string]struct {
		arrange      func(*setupAPI)
		want, absent string
	}{
		"plan limit": {func(f *setupAPI) { f.limit = 1 }, "trigger limit", "scope"},
		"scope": {func(f *setupAPI) { f.force["key:POST /triggers"] = http.StatusForbidden },
			"lacks the trigger:create scope", "limit"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSetupEnv(t)
			e.write(".config/ostra/"+e.keyName(e.api), e.api.addKey(hookScopes...)+"\n")
			e.write(hooksJSON, `{"api_url":"`+e.api.URL+`","api_key_file":"`+e.keyName(e.api)+`","group":""}`)
			tt.arrange(e.api)
			e.hookEvent("s1", "UserPromptSubmit")
			out := e.hookEvent("s2", "SessionStart")
			assert.Contains(t, out, tt.want)
			assert.NotContains(t, out, tt.absent)
		})
	}
}

func TestHookSetupAdviceNamesTheServer(t *testing.T) {
	for name, tt := range map[string]struct {
		arrange func(*setupAPI)
		advice  []string
	}{
		"failed setup": {func(f *setupAPI) { f.force["POST /keys"] = 500 },
			[]string{"ostra hook setup codex"}},
		"key creation gateway": {func(f *setupAPI) { f.force["POST /keys"] = http.StatusBadGateway },
			[]string{"ostra api-keys list"}},
		"revocation": {func(f *setupAPI) {
			f.force["DELETE /keys"] = 500
		}, []string{"ostra api-keys revoke <id>"}},
		"session lost on triggers": {func(f *setupAPI) { f.force["POST /triggers"] = 401 },
			[]string{"ostra login"}},
		"session lost on the key": {func(f *setupAPI) { f.force["POST /keys"] = 401 },
			[]string{"ostra login"}},
		"session lost on revocation": {func(f *setupAPI) { f.force["DELETE /keys"] = 401 },
			[]string{"ostra login", "ostra api-keys revoke <id>"}},
	} {
		for _, other := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "", true: ", another server"}[other], func(t *testing.T) {
				if runtime.GOOS == "windows" {
					t.Skip("symlinks")
				}
				e := newSetupEnv(t)
				f, args := e.api, []string{"-o", "table"}
				if other {
					f = e.other()
					args = append(args, "--endpoint", f.URL+"/api/v1")
				}
				tt.arrange(f)
				if name == "revocation" || name == "session lost on revocation" {
					f.onCreate = func() { _ = os.MkdirAll(e.keyFileOf(f), 0o700) }
				}
				code, out, errOut := e.setup(args...)
				assert.NotEqual(t, 0, code, out+errOut)
				for _, command := range tt.advice {
					if strings.Contains(command, "<id>") {
						require.Len(t, f.keys, 1)
						command = strings.Replace(command, "<id>", f.keys[0].id, 1)
					}
					if other {
						assert.Contains(t, out, command+" --endpoint "+f.URL+"/api/v1")
					} else {
						assert.Contains(t, out, command+"`")
					}
				}
			})
		}
	}

	t.Run("session lost while reading", func(t *testing.T) {
		e := newSetupEnv(t)
		b := e.other()
		b.force["GET /groups"] = 401
		code, _, errOut := e.setup("--endpoint", b.URL+"/api/v1")
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut, "ostra login --endpoint "+b.URL+"/api/v1")
	})
}

func TestHookSetupWithTheKeyInTheEnvironmentOnly(t *testing.T) {
	e := newSetupEnv(t)
	t.Setenv("OSTRA_HOOK_API_KEY", e.api.addKey(hookScopes...))
	code, out, errOut := e.setup("-o", "table")
	require.Equal(t, 0, code, out+errOut)
	assert.NotContains(t, out, "there is no key")
	assert.NotContains(t, out, "is replaced")
	assert.Contains(t, out, "OSTRA_HOOK_API_KEY is not checked")
}

func TestHookSetupConflictThenUnreadableList(t *testing.T) {
	e := newSetupEnv(t)
	e.api.hidden["codex-compact"] = true
	e.api.after["POST /triggers"] = func() { e.api.force["GET /triggers"] = http.StatusTooManyRequests }
	code, out, errOut := e.setup("-o", "table")
	assert.Equal(t, client.MapExitCode(http.StatusTooManyRequests), code, out+errOut)
	assert.Contains(t, out, "could not be listed: HTTP 429")
	assert.NotContains(t, out, "slugs are unique")
}

func TestHookSetupMoveRefusedWithTheKeyInTheEnvironmentOnly(t *testing.T) {
	e := newSetupEnv(t)
	a, b := e.api, e.other()
	t.Setenv("OSTRA_HOOK_API_KEY", a.addKey(hookScopes...))
	content := `{"api_url":"` + a.URL + `"}`
	e.write(hooksJSON, content)

	code, out, errOut := e.setup("--endpoint", b.URL+"/api/v1")
	assert.Equal(t, 1, code, out+errOut)
	assert.Equal(t, content, e.read(e.path(hooksJSON)))
	e.hookEvent("s1", "UserPromptSubmit")
	assert.Empty(t, b.received())
}

func TestHookSetupMovingBackNamesThePreviousKey(t *testing.T) {
	e := newSetupEnv(t)
	a, b := e.api, e.other()
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	code, _, _ = e.setup("--endpoint", b.URL+"/api/v1")
	require.Equal(t, 0, code)
	revoke := "ostra api-keys revoke " + b.keys[0].id + " --endpoint " + b.URL + "/api/v1"

	code, out, errOut := e.setup("--endpoint", a.URL+"/api/v1", "--dry-run", "-o", "table")
	require.Equal(t, 0, code, out+errOut)
	assert.NotContains(t, out, "previous key")

	code, out, errOut = e.setup("--endpoint", a.URL+"/api/v1", "-o", "table")
	require.Equal(t, 0, code, out+errOut)
	assert.Equal(t, 1, a.count("POST /keys"), "nothing new is created")
	assert.Contains(t, out, revoke)
}

// hooks.json already names the file of the new key: the hook reads it.
func TestHookSetupUnwritableConfigKeepsTheKeyInUse(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory that cannot be written")
	}
	e := newSetupEnv(t)
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	e.write("locked/hooks.json", e.read(e.path(hooksJSON)))
	require.NoError(t, os.Remove(e.path(hooksJSON)))
	require.NoError(t, os.Symlink(e.path("locked/hooks.json"), e.path(hooksJSON)))
	require.NoError(t, os.Chmod(e.path("locked"), 0o500))
	t.Cleanup(func() { _ = os.Chmod(e.path("locked"), 0o700) })
	e.api.keys = nil

	code, out, errOut := e.setup("--group", "X", "-o", "table")
	assert.Equal(t, 1, code, out+errOut)
	require.Len(t, e.api.keys, 1)
	assert.Equal(t, e.api.keys[0].key+"\n", e.read(e.keyFile()))
	assert.Empty(t, e.api.revoked)
}

func TestHookSetupForgetsTheFailuresOfThePreviousKey(t *testing.T) {
	e := newSetupEnv(t)
	code, _, _ := e.setup()
	require.Equal(t, 0, code)
	e.api.keys = nil
	e.hookEvent("s1", "UserPromptSubmit")

	code, out, errOut := e.setup()
	require.Equal(t, 0, code, out+errOut)
	assert.Empty(t, e.hookEvent("s2", "SessionStart"))
}

// Another account's trigger that only has the name of a slug is not that trigger.
func TestSharedTriggerMatchedByNameIsNotUsed(t *testing.T) {
	bob := func(e *setupEnv, name string) string {
		id := uuid.NewString()
		e.api.triggers = []setupObj{{"id": id, "slug": "bobs-thing", "name": name, "shared": true}}
		return id
	}
	t.Run("setup", func(t *testing.T) {
		e := newSetupEnv(t)
		id := bob(e, "codex-compact")
		code, out, errOut := e.setup("-o", "table")
		require.Equal(t, 0, code, out+errOut)
		assert.Len(t, e.api.triggers, codexSlugs+1, "the user gets their own")
		e.hookEvent("s1", "PreCompact")
		e.hookEvent("s1", "PostCompact")
		assert.NotZero(t, e.api.count("POST /triggers/"))
		assert.Zero(t, e.api.count("POST /triggers/"+id))
	})
	t.Run("hook", func(t *testing.T) {
		e := newSetupEnv(t)
		id := bob(e, "codex-user-prompt")
		e.write(".config/ostra/"+e.keyName(e.api), e.api.addKey(hookScopes...)+"\n")
		e.write(hooksJSON, `{"api_url":"`+e.api.URL+`","api_key_file":"`+e.keyName(e.api)+`"}`)
		e.sendHookEvent()
		assert.Len(t, e.api.triggers, codexSlugs+1)
		assert.Equal(t, 1, e.api.count("POST /triggers/"))
		assert.Zero(t, e.api.count("POST /triggers/"+id))
	})
}

// The key file of setup named through a link to the config directory.
func TestHookKeyThroughADirectoryAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	arrange := func(t *testing.T) (e *setupEnv, alias func(*setupAPI) string) {
		e = newSetupEnv(t)
		code, _, _ := e.setup()
		require.Equal(t, 0, code)
		require.NoError(t, os.MkdirAll(e.path("dotfiles"), 0o700))
		require.NoError(t, os.Symlink(e.path(".config/ostra"), e.path("dotfiles/ostra")))
		return e, func(f *setupAPI) string { return e.path("dotfiles/ostra/" + e.keyName(f)) }
	}
	t.Run("another server", func(t *testing.T) {
		e, alias := arrange(t)
		a, b := e.api, e.other()
		e.write(hooksJSON, `{"api_url":"`+b.URL+`","api_key_file":"`+alias(a)+`"}`)
		e.hookEvent("s1", "UserPromptSubmit")
		assert.Contains(t, e.hookEvent("s1", "SessionStart"), "not sent")
		assert.Empty(t, b.received())
	})
	// It is still the file of setup: replaced in place, hooks.json left alone.
	t.Run("rejected key", func(t *testing.T) {
		e, alias := arrange(t)
		content := `{"api_url":"` + e.api.URL + `","api_key_file":"` + alias(e.api) + `"}`
		e.write(hooksJSON, content)
		e.api.keys = nil
		code, out, errOut := e.setup("-o", "table")
		require.Equal(t, 0, code, out+errOut)
		require.Len(t, e.api.keys, 1)
		assert.Equal(t, e.api.keys[0].key+"\n", e.read(e.keyFile()))
		assert.Equal(t, content, e.read(e.path(hooksJSON)))
		assert.NotContains(t, out, "left in place")
		assert.Equal(t, 1, strings.Count(out, "is not revoked"))
	})
}
