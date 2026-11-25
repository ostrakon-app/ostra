package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
)

const (
	testTrigger = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	otherUUID   = "11111111-2222-4333-8444-555555555555"
)

type recorder struct {
	mu     sync.Mutex
	paths  []string
	bodies []string
	keys   []string
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.paths)
}

// metadata decodes the metadata object of the first recorded body.
func (r *recorder) metadata(t *testing.T) map[string]any {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	require.NotEmpty(t, r.bodies)
	var body struct {
		Metadata map[string]any `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal([]byte(r.bodies[0]), &body))
	return body.Metadata
}

// newSendEnv starts an httptest API answering with status (after delay) and
// points ostra at it with a hermetic HOME / XDG_STATE_HOME.
func newSendEnv(t *testing.T, status int, delay time.Duration) (*recorder, string) {
	t.Helper()
	resetSendState(t)

	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.paths = append(rec.paths, r.URL.Path)
		rec.bodies = append(rec.bodies, string(b))
		rec.keys = append(rec.keys, r.Header.Get("X-API-Key"))
		rec.mu.Unlock()
		time.Sleep(delay)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status >= 400 {
			_, _ = w.Write([]byte(`{"error":"boom","message":"it broke"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"evt-1"}`))
	}))
	t.Cleanup(srv.Close)

	t.Setenv("OSTRA_ENDPOINT", srv.URL)
	t.Setenv("OSTRA_API_KEY", "sk_test")
	return rec, filepath.Join(os.Getenv("XDG_STATE_HOME"), "ostra", "failed.log")
}

// resetSendState clears flag values (they persist across Execute calls),
// isolates HOME and swaps the package seams.
func resetSendState(t *testing.T) {
	t.Helper()
	resetRootFlags(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("OSTRA_TIMEOUT", "")
	t.Setenv("OSTRA_CONNECT_TIMEOUT", "")

	for _, c := range []*cobra.Command{rootCmd, eventsSendCmd} {
		resetFlagSet(c)
	}

	oldStdin, oldDetach := stdin, detachFn
	t.Cleanup(func() { stdin, detachFn = oldStdin, oldDetach })
}

// resetFlagSet puts every flag of c back to its default and clears Changed.
func resetFlagSet(c *cobra.Command) {
	for _, fs := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
		fs.VisitAll(func(f *pflag.Flag) {
			if sv, ok := f.Value.(interface{ Replace([]string) error }); ok {
				_ = sv.Replace(nil)
			} else {
				_ = f.Value.Set(f.DefValue)
			}
			f.Changed = false
		})
	}
}

func runSend(t *testing.T, args ...string) (string, error) {
	t.Helper()
	rootCmd.SetArgs(append([]string{"events", "send"}, args...))
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	return out, err
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	require.NoError(t, err)
	return string(data)
}

func saveConfig(t *testing.T, mutate func(*config.Config)) {
	t.Helper()
	c := config.New()
	mutate(c)
	require.NoError(t, c.SaveTo(config.DefaultPath()))
}

func TestEventsSend_MetaParsing(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		want  map[string]any
	}{
		{"typed values", []string{"--meta", "n=5", "--meta", "b=true", "--meta", "z=null", "--meta", "s=plain"},
			"", map[string]any{"n": float64(5), "b": true, "z": nil, "s": "plain"}},
		{"object and array", []string{"--meta", `o={"a":1}`, "--meta", "l=[1,2]"},
			"", map[string]any{"o": map[string]any{"a": float64(1)}, "l": []any{float64(1), float64(2)}}},
		{"commas stay in the value", []string{"--meta", "tags=a,b,c"},
			"", map[string]any{"tags": "a,b,c"}},
		{"meta-str forces a string", []string{"--meta-str", "n=5"},
			"", map[string]any{"n": "5"}},
		{"meta-json", []string{"--meta-json", `{"a":1,"nested":{"x":true}}`},
			"", map[string]any{"a": float64(1), "nested": map[string]any{"x": true}}},
		{"meta wins over meta-json", []string{"--meta-json", `{"a":1,"keep":"k"}`, "--meta", "a=2"},
			"", map[string]any{"a": float64(2), "keep": "k"}},
		{"meta-json from stdin", []string{"--meta-json", "-"},
			`{"from":"stdin","n":3}`, map[string]any{"from": "stdin", "n": float64(3)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, _ := newSendEnv(t, 201, 0)
			stdin = strings.NewReader(tt.stdin)

			_, err := runSend(t, append([]string{testTrigger}, tt.args...)...)
			require.NoError(t, err)
			assert.Equal(t, tt.want, rec.metadata(t))
			assert.Equal(t, "/triggers/"+testTrigger+"/events", rec.paths[0])
			assert.Equal(t, "sk_test", rec.keys[0])
		})
	}
}

func TestEventsSend_MetaErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"no equals":            {testTrigger, "--meta", "novalue"},
		"meta-json not object": {testTrigger, "--meta-json", "[1]"},
		"both read stdin":      {testTrigger, "--meta-json", "-", "--batch", "-"},
	} {
		t.Run(name, func(t *testing.T) {
			rec, _ := newSendEnv(t, 201, 0)
			_, err := runSend(t, args...)
			require.Error(t, err)
			assert.Zero(t, rec.count())
		})
	}
}

func TestEventsSend_BatchFromStdin(t *testing.T) {
	rec, _ := newSendEnv(t, 200, 0)
	stdin = strings.NewReader(`{"events":[{"metadata":{"a":1}}]}`)

	_, err := runSend(t, testTrigger, "--batch", "-")
	require.NoError(t, err)
	require.Equal(t, 1, rec.count())
	assert.Equal(t, "/triggers/"+testTrigger+"/events/batch", rec.paths[0])
	assert.Contains(t, rec.bodies[0], `"a":1`)
}

func TestEventsSend_JSONOutputPrintsResponse(t *testing.T) {
	newSendEnv(t, 201, 0)
	out, err := runSend(t, testTrigger, "-o", "json")
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":{"id":"evt-1"}}`, out)
}

func TestEventsSend_Aliases(t *testing.T) {
	t.Run("config alias resolves", func(t *testing.T) {
		rec, _ := newSendEnv(t, 201, 0)
		saveConfig(t, func(c *config.Config) { require.NoError(t, c.Set("alias.pc-hit", otherUUID)) })
		_, err := runSend(t, "pc-hit")
		require.NoError(t, err)
		assert.Equal(t, "/triggers/"+otherUUID+"/events", rec.paths[0])
	})
	t.Run("uuid passes through", func(t *testing.T) {
		rec, _ := newSendEnv(t, 201, 0)
		_, err := runSend(t, testTrigger)
		require.NoError(t, err)
		assert.Equal(t, "/triggers/"+testTrigger+"/events", rec.paths[0])
	})
	t.Run("unknown slug fails before the network", func(t *testing.T) {
		rec, _ := newSendEnv(t, 201, 0)
		_, err := runSend(t, "nope")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unknown trigger alias "nope"`)
		assert.Zero(t, rec.count())
	})
	t.Run("aliases file overrides config", func(t *testing.T) {
		rec, _ := newSendEnv(t, 201, 0)
		saveConfig(t, func(c *config.Config) { require.NoError(t, c.Set("alias.x", testTrigger)) })
		f := filepath.Join(t.TempDir(), "aliases.json")
		require.NoError(t, os.WriteFile(f, []byte(`{"x":"`+otherUUID+`"}`), 0600))
		_, err := runSend(t, "x", "--aliases-file", f)
		require.NoError(t, err)
		assert.Equal(t, "/triggers/"+otherUUID+"/events", rec.paths[0])
	})
}

func TestEventsSend_SyncStrictRequireHook(t *testing.T) {
	newSendEnv(t, 201, 0)
	_, err := runSend(t, testTrigger, "--sync")
	require.Error(t, err)
}

func TestEventsSend_HookSync(t *testing.T) {
	t.Run("500 exits 0 and logs", func(t *testing.T) {
		rec, logPath := newSendEnv(t, 500, 0)
		out, err := runSend(t, testTrigger, "--hook", "--sync")
		require.NoError(t, err)
		assert.Empty(t, out)
		assert.Equal(t, 1, rec.count())
		log := readLog(t, logPath)
		assert.Contains(t, log, "trigger="+testTrigger)
		assert.Contains(t, log, "HTTP 500")
	})
	t.Run("timeout exits 0 and logs", func(t *testing.T) {
		_, logPath := newSendEnv(t, 201, 400*time.Millisecond)
		_, err := runSend(t, testTrigger, "--hook", "--sync", "--timeout", "50ms")
		require.NoError(t, err)
		assert.Contains(t, readLog(t, logPath), "timed out")
	})
	t.Run("unknown alias exits 0 and logs", func(t *testing.T) {
		rec, logPath := newSendEnv(t, 201, 0)
		_, err := runSend(t, "nope", "--hook", "--sync")
		require.NoError(t, err)
		assert.Zero(t, rec.count())
		assert.Contains(t, readLog(t, logPath), "unknown trigger alias")
	})
	t.Run("success adds host and ts, keeps caller values", func(t *testing.T) {
		rec, logPath := newSendEnv(t, 201, 0)
		_, err := runSend(t, testTrigger, "--hook", "--sync", "--meta", "host=custom")
		require.NoError(t, err)
		meta := rec.metadata(t)
		assert.Equal(t, "custom", meta["host"])
		assert.NotEmpty(t, meta["ts"])
		assert.Empty(t, readLog(t, logPath))
	})
	t.Run("log is capped", func(t *testing.T) {
		_, logPath := newSendEnv(t, 500, 0)
		for i := 0; i < 4; i++ {
			_, err := runSend(t, testTrigger, "--hook", "--sync", "--fail-log-max-lines", "2")
			require.NoError(t, err)
		}
		assert.Len(t, strings.Split(strings.TrimSpace(readLog(t, logPath)), "\n"), 2)
	})
}

func TestEventsSend_HookStrictExitCodes(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		delay   time.Duration
		args    []string
		want    int
		logPart string
	}{
		{"500", 500, 0, nil, 1, "HTTP 500"},
		{"404", 404, 0, nil, 4, "HTTP 404"},
		{"timeout", 201, 400 * time.Millisecond, []string{"--timeout", "50ms"}, client.ExitTimeout, "timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, logPath := newSendEnv(t, tt.status, tt.delay)
			_, err := runSend(t, append([]string{testTrigger, "--hook", "--strict"}, tt.args...)...)
			require.Error(t, err)
			assert.Equal(t, tt.want, exitCodeFor(err))
			assert.Contains(t, readLog(t, logPath), tt.logPart)
		})
	}
}

func TestEventsSend_HookTruncation(t *testing.T) {
	rec, _ := newSendEnv(t, 201, 0)
	_, err := runSend(t, testTrigger, "--hook", "--sync", "--max-body", "200",
		"--meta-str", "blob="+strings.Repeat("x", 1000))
	require.NoError(t, err)
	meta := rec.metadata(t)
	assert.Equal(t, true, meta["truncated"])
	assert.NotContains(t, meta, "blob")
	assert.NotEmpty(t, meta["host"])
	assert.Less(t, len(rec.bodies[0]), 200)
}

func TestEventsSend_HookDetaches(t *testing.T) {
	t.Run("hands the payload to the child and returns", func(t *testing.T) {
		rec, logPath := newSendEnv(t, 201, 0)
		var got detachSpec
		detachFn = func(s detachSpec) error { got = s; return nil }

		_, err := runSend(t, testTrigger, "--hook", "--meta", "n=1", "--endpoint", "http://x.test/api/v1")
		require.NoError(t, err)
		assert.Zero(t, rec.count(), "parent must not send")
		assert.Equal(t, []string{"events", "send", testTrigger, "--hook", "--sync", "--payload-stdin",
			"--endpoint=http://x.test/api/v1"}, got.Args)
		assert.JSONEq(t, `{"n":1}`, string(mustMeta(t, got.Payload, "n")))
		assert.Empty(t, readLog(t, logPath))
	})
	t.Run("detach failure is logged, exit 0", func(t *testing.T) {
		_, logPath := newSendEnv(t, 201, 0)
		detachFn = func(detachSpec) error { return io.ErrClosedPipe }
		_, err := runSend(t, testTrigger, "--hook")
		require.NoError(t, err)
		assert.Contains(t, readLog(t, logPath), "detach")
	})
	t.Run("child posts the stdin payload", func(t *testing.T) {
		rec, _ := newSendEnv(t, 201, 0)
		stdin = strings.NewReader(`{"metadata":{"from":"parent"}}`)
		_, err := runSend(t, testTrigger, "--hook", "--sync", "--payload-stdin")
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"from": "parent"}, rec.metadata(t))
	})
}

func TestResolveAPIKey_FileAndPriority(t *testing.T) {
	rec, _ := newSendEnv(t, 201, 0)
	t.Setenv("OSTRA_API_KEY", "")
	keyFile := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(keyFile, []byte("sk_from_file\n"), 0600))

	_, err := runSend(t, testTrigger, "--api-key-file", keyFile)
	require.NoError(t, err)
	assert.Equal(t, "sk_from_file", rec.keys[0])
}

func mustMeta(t *testing.T, payload []byte, key string) []byte {
	t.Helper()
	var body struct {
		Metadata map[string]json.RawMessage `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal(payload, &body))
	for _, k := range []string{"host", "ts"} {
		assert.Contains(t, body.Metadata, k)
	}
	return []byte(`{"` + key + `":` + string(body.Metadata[key]) + `}`)
}

// runMain drives main's run() so pre-run and cobra failures are covered too.
func runMain(t *testing.T, args ...string) int {
	t.Helper()
	var code int
	captureStdout(t, func() { code = run(append([]string{"events", "send"}, args...)) })
	return code
}

func TestRun_HookAlwaysExitsZeroAndLogs(t *testing.T) {
	missingKey := filepath.Join(t.TempDir(), "nope")
	tests := []struct {
		name string
		env  map[string]string
		args []string
	}{
		{"missing api key file", nil, []string{testTrigger, "--hook", "--api-key-file", missingKey}},
		{"bad timeout flag", nil, []string{testTrigger, "--hook", "--timeout=abc"}},
		{"negative timeout", nil, []string{testTrigger, "--hook", "--timeout=-1s"}},
		{"missing argument", nil, []string{"--hook"}},
		{"bad timeout env", map[string]string{"OSTRA_TIMEOUT": "zz"}, []string{testTrigger, "--hook"}},
		{"unknown flag", nil, []string{testTrigger, "--hook", "--nope"}},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/hook", func(t *testing.T) {
			_, logPath := newSendEnv(t, 201, 0)
			detachFn = func(detachSpec) error { return nil }
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			assert.Equal(t, 0, runMain(t, tt.args...))
			assert.NotEmpty(t, readLog(t, logPath))
		})
		t.Run(tt.name+"/strict", func(t *testing.T) {
			_, logPath := newSendEnv(t, 201, 0)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			assert.NotEqual(t, 0, runMain(t, append(tt.args, "--strict")...))
			_ = logPath
		})
	}
}

func TestRun_HookRecoversFromPanic(t *testing.T) {
	_, logPath := newSendEnv(t, 201, 0)
	detachFn = func(detachSpec) error { panic("boom") }
	assert.Equal(t, 0, runMain(t, testTrigger, "--hook"))
	assert.Contains(t, readLog(t, logPath), "panic: boom")
}

func TestRun_NonHookKeepsRealExitCode(t *testing.T) {
	newSendEnv(t, 404, 0)
	assert.Equal(t, 4, runMain(t, testTrigger))
}

func TestHookDetach_APIKeyNeverOnArgvAndParentReturnsFast(t *testing.T) {
	rec, _ := newSendEnv(t, 201, 0)
	t.Setenv("OSTRA_API_KEY", "")
	var got detachSpec
	detachFn = func(s detachSpec) error { got = s; return nil }

	start := time.Now()
	require.Equal(t, 0, runMain(t, testTrigger, "--hook", "--api-key", "sk_secret_value",
		"--api-key-file", "/dev/null", "--endpoint", "http://x.test/api/v1"))
	assert.Less(t, time.Since(start), time.Second)

	assert.Zero(t, rec.count())
	for _, a := range got.Args {
		assert.NotContains(t, a, "sk_secret_value")
	}
	assert.NotContains(t, got.Args, "--api-key")
	assert.Contains(t, got.Env, "OSTRA_API_KEY=sk_secret_value")
}

// TestHelperProcess is the child of TestSpawnDetached_LargePayload: it drains
// stdin and records how many bytes it got.
func TestHelperProcess(t *testing.T) {
	out := os.Getenv("OSTRA_TEST_HELPER_OUT")
	if out == "" {
		t.Skip("helper process only")
	}
	data, _ := io.ReadAll(os.Stdin)
	_ = os.WriteFile(out, []byte(strings.TrimSpace(strconv.Itoa(len(data)))), 0600)
}

func TestSpawnDetached_LargePayload(t *testing.T) {
	out := filepath.Join(t.TempDir(), "n")
	payload := []byte(strings.Repeat("x", 1<<20)) // well above the 64 KB pipe buffer

	start := time.Now()
	require.NoError(t, spawnDetached(detachSpec{
		Args:    []string{"-test.run=^TestHelperProcess$"},
		Env:     []string{"OSTRA_TEST_HELPER_OUT=" + out},
		Payload: payload,
	}))
	assert.Less(t, time.Since(start), 2*time.Second)

	require.Eventually(t, func() bool {
		b, err := os.ReadFile(out)
		return err == nil && string(b) == strconv.Itoa(len(payload))
	}, 5*time.Second, 20*time.Millisecond)
}

// The API answers 202 on event ingestion; any 2xx must count as success.
func TestEventsSend_Accepted202(t *testing.T) {
	t.Run("single prints sent", func(t *testing.T) {
		rec, _ := newSendEnv(t, 202, 0)
		out, err := runSend(t, testTrigger, "-o", "table")
		require.NoError(t, err)
		assert.Equal(t, 1, rec.count())
		assert.Contains(t, out, "Event sent.")
	})
	t.Run("single -o json prints the response envelope", func(t *testing.T) {
		newSendEnv(t, 202, 0)
		out, err := runSend(t, testTrigger, "-o", "json")
		require.NoError(t, err)
		assert.JSONEq(t, `{"data":{"id":"evt-1"}}`, out)
	})
	t.Run("batch file", func(t *testing.T) {
		rec, _ := newSendEnv(t, 202, 0)
		file := filepath.Join(t.TempDir(), "batch.json")
		require.NoError(t, os.WriteFile(file, []byte(`{"events":[{"metadata":{"a":1}}]}`), 0o600))
		_, err := runSend(t, testTrigger, "--batch", file)
		require.NoError(t, err)
		assert.Equal(t, 1, rec.count())
	})
	t.Run("batch stdin", func(t *testing.T) {
		rec, _ := newSendEnv(t, 202, 0)
		stdin = strings.NewReader(`{"events":[{"metadata":{"a":1}}]}`)
		_, err := runSend(t, testTrigger, "--batch", "-")
		require.NoError(t, err)
		assert.Equal(t, 1, rec.count())
	})
	t.Run("hook sync logs nothing", func(t *testing.T) {
		rec, logPath := newSendEnv(t, 202, 0)
		_, err := runSend(t, testTrigger, "--hook", "--sync")
		require.NoError(t, err)
		assert.Equal(t, 1, rec.count())
		assert.Empty(t, readLog(t, logPath))
	})
	t.Run("hook strict exits 0 and logs nothing", func(t *testing.T) {
		rec, logPath := newSendEnv(t, 202, 0)
		_, err := runSend(t, testTrigger, "--hook", "--strict")
		require.NoError(t, err)
		assert.Equal(t, 1, rec.count())
		assert.Empty(t, readLog(t, logPath))
	})
}
