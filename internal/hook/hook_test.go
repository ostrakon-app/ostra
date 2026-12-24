package hook

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type m = map[string]any

func tokensOf(in, cached, write, out int) m {
	return m{"input_tokens": in, "cached_input_tokens": cached, "cache_write_input_tokens": write, "output_tokens": out}
}

func request(turn, id, model string, usage m) m {
	return m{"turn_id": turn, "thread_id": "s1", "request_id": id, "attempt_number": 1, "kind": "sampling",
		"model": model, "status": "completed", "token_usage": usage}
}

func failed(turn, id string, attempt int) m {
	return m{"turn_id": turn, "thread_id": "s1", "request_id": id, "attempt_number": attempt, "kind": "sampling",
		"model": "gpt-6-luna", "status": "failed", "error": "PRIVATE_ERROR", "token_usage": nil}
}

func TestEventsMapToTriggers(t *testing.T) {
	h := newHarness(t)
	h.hook("SessionStart", m{"source": "startup"})
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PreToolUse", m{"turn_id": "t1", "tool_name": "Bash", "tool_input": m{"command": "git status"}})
	h.hook("PreToolUse", m{"turn_id": "t1", "tool_name": "mcp__srv__do", "tool_input": m{}})
	h.hook("SubagentStart", m{"turn_id": "t2", "agent_id": "a1", "agent_type": "default"})
	h.hook("SubagentStop", m{"turn_id": "t2", "agent_id": "a1", "agent_type": "default"})
	h.hook("PreCompact", m{"turn_id": "t1"})
	h.hook("PostToolUse", m{"turn_id": "t1", "tool_name": "Bash"})
	h.hook("PermissionRequest", m{"turn_id": "t1", "tool_name": "Bash"})
	h.hook("PreModelRequest", m{"turn_id": "t1"})
	h.hook("Stop", m{"turn_id": "t1"})
	h.hook("Nonsense", m{"turn_id": "t1"})
	h.hook("SessionEnd", m{"reason": "other"})

	assert.Equal(t, []string{"codex-session-start", "codex-user-prompt", "codex-tool-use", "codex-tool-use",
		"codex-mcp-tool-use", "codex-agent-spawn", "codex-agent-stop", "codex-compact", "codex-turn-end",
		"codex-session-stop"}, h.api.slugs())

	start := h.api.eventsOf("codex-session-start")[0]
	assert.Equal(t, "codex", start["source"])
	assert.Equal(t, "codex-session-start", start["trigger"])
	assert.Equal(t, "SessionStart", start["tool"])
	assert.Equal(t, "startup", start["session_source"])
	assert.Equal(t, "s1", start["session"])
	assert.Equal(t, "alice", start["user"])
	assert.Equal(t, "unknown", start["domain"])
	assert.NotEmpty(t, start["host"])
	assert.Equal(t, filepath.Base(h.home), start["cwd"])
	assert.Equal(t, "", start["file"])
	assert.Equal(t, "git", h.api.eventsOf("codex-tool-use")[0]["file"])
	assert.Equal(t, "default", h.api.eventsOf("codex-agent-spawn")[0]["agent_type"])
	assert.Equal(t, "other", h.api.eventsOf("codex-session-stop")[0]["reason"])
	for _, k := range h.api.keys {
		assert.Equal(t, testKey, k)
	}
}

func TestOnlySessionStartPrints(t *testing.T) {
	h := newHarness(t)
	for _, ev := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd", "PostModelRequest"} {
		assert.Empty(t, h.hook(ev, m{"turn_id": "t"}), ev)
	}
}

func TestMalformedInput(t *testing.T) {
	h := newHarness(t)
	for _, payload := range []string{"", "{", "[]", "null", "\x00\x01", `{"session_id":`} {
		for _, ev := range []string{"SessionStart", "Stop"} {
			var out strings.Builder
			h.runner.Handle("codex", ev, strings.NewReader(payload), &out)
			assert.Empty(t, out.String())
		}
	}
	h.runner.Handle("nobody", "Stop", strings.NewReader("{}"), &strings.Builder{})
	h.runner.Handle("codex", "Stop", nil, &strings.Builder{})
	h.runner.Deliver(strings.NewReader("garbage"))
	assert.Empty(t, h.api.slugs())

	// A field of an unexpected type does not lose the event.
	h.runner.Handle("codex", "UserPromptSubmit", strings.NewReader(`{"session_id":"s","turn_id":7}`), &strings.Builder{})
	assert.Equal(t, []string{"codex-user-prompt"}, h.api.slugs())
}

func TestPayloadOverTheCapIsIgnored(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"prompt": strings.Repeat("x", maxPayload)})
	assert.Empty(t, h.api.slugs())
}

func TestTokensAndCost(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	// input includes cached and cache write.
	h.hook("PostModelRequest", request("t1", "r1", "gpt-6-luna", tokensOf(20000, 8000, 2000, 100)))
	h.hook("PostModelRequest", request("t1", "r2", "gpt-6-sol", tokensOf(1000, 2000, 0, 900)))
	h.hook("PostModelRequest", request("t1", "r2", "gpt-6-sol", tokensOf(1000, 2000, 0, 900))) // the same one again
	h.hook("Stop", m{"turn_id": "t1"})

	end := h.api.eventsOf("codex-turn-end")[0]
	assert.Equal(t, "gpt-6-sol", end["model"], "the model with most output")
	assert.EqualValues(t, 10000, end["tok_in"], "20000-8000-2000, and floored at 0")
	assert.EqualValues(t, 10000, end["tok_cache_read"])
	assert.EqualValues(t, 2000, end["tok_cache_write"])
	assert.EqualValues(t, 1000, end["tok_out"])
	// luna: 10000*0.10 + 8000*0.01 + 2000*0.125 + 100*0.50 = 1380 /1e6
	// sol:  0 + 2000*0.20 + 900*10 = 9400 /1e6
	assert.InDelta(t, 0.01078, end["cost_usd"], 1e-9)
	assert.Contains(t, end, "session_label")
	assert.Contains(t, end, "ticket")
	assert.NotContains(t, h.files(), `gpt-6-sol`, "the counters are removed once consumed")
}

func TestCostIsPerRequestForLongContext(t *testing.T) {
	h := newHarness(t)
	h.hook("PostModelRequest", request("t1", "r1", "gpt-6-sol", tokensOf(272000, 0, 0, 0)))
	h.hook("PostModelRequest", request("t1", "r2", "gpt-6-sol", tokensOf(272001, 0, 0, 1000)))
	h.hook("Stop", m{"turn_id": "t1"})
	// 272000*2 + 272001*4 + 1000*15
	assert.InDelta(t, 1.647004, h.api.eventsOf("codex-turn-end")[0]["cost_usd"], 1e-9)
}

func TestNoPartialCost(t *testing.T) {
	for name, second := range map[string]m{
		"unknown model":       request("t1", "r2", "gpt-9", tokensOf(10, 0, 0, 1)),
		"no long rate":        request("t1", "r2", "gpt-5.4-mini", tokensOf(300000, 0, 0, 1)),
		"no cache write rate": request("t1", "r2", "gpt-5.5", tokensOf(10, 0, 5, 1)),
		"completed, no usage": request("t1", "r2", "gpt-6-luna", nil),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.hook("PostModelRequest", request("t1", "r1", "gpt-6-luna", tokensOf(10, 0, 0, 1)))
			h.hook("PostModelRequest", second)
			h.hook("Stop", m{"turn_id": "t1"})
			end := h.api.eventsOf("codex-turn-end")[0]
			assert.NotContains(t, end, "cost_usd")
			assert.Contains(t, end, "tok_in")
		})
	}
}

func TestUserPrices(t *testing.T) {
	h := newHarness(t)
	h.config(m{"prices": m{"my-model": m{"input": 1, "output": 2}, "gpt-6-luna": m{"output": 3}}})
	h.hook("PostModelRequest", request("t1", "r1", "my-model-2026-01-02", tokensOf(1000000, 0, 0, 0)))
	h.hook("Stop", m{"turn_id": "t1"})
	assert.NotContains(t, h.api.eventsOf("codex-turn-end")[0], "cost_usd", "above 272k without a long rate")

	h.hook("PostModelRequest", request("t2", "r2", "my-model", tokensOf(1000, 0, 0, 1000)))
	h.hook("PostModelRequest", request("t2", "r3", "gpt-6-luna", tokensOf(1000, 0, 0, 1000)))
	h.hook("Stop", m{"turn_id": "t2"})
	// (1000+2000) + (1000*0.10+1000*3)
	assert.InDelta(t, 0.0061, h.api.eventsOf("codex-turn-end")[1]["cost_usd"], 1e-9)

	h.config(m{"prices": "cheap"})
	assert.Contains(t, systemMessage(t, h.hook("SessionStart", nil)), "prices")
	h.hook("PostModelRequest", request("t3", "r4", "gpt-6-luna", tokensOf(10, 0, 0, 1)))
	h.hook("Stop", m{"turn_id": "t3"})
	assert.NotContains(t, h.api.eventsOf("codex-turn-end")[2], "cost_usd")
}

func TestSubagentUsageGoesOnAgentStop(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", request("t1", "r1", "gpt-6-luna", tokensOf(10, 0, 0, 1)))
	sub := request("t2", "r2", "gpt-6-sol", tokensOf(500, 100, 0, 7))
	sub["agent_id"], sub["thread_id"] = "a1", "a1"
	h.hook("PostModelRequest", sub)
	bad := failed("t2", "r3", 1)
	bad["agent_id"], bad["thread_id"] = "a1", "a1"
	h.hook("PostModelRequest", bad)
	h.grace()
	h.hook("SubagentStop", m{"turn_id": "t2", "agent_id": "a1"})
	assert.Empty(t, h.api.eventsOf("codex-turn-end"), "a subagent's failure does not end the turn")
	h.hook("Stop", m{"turn_id": "t1"})

	agent := h.api.eventsOf("codex-agent-stop")[0]
	assert.EqualValues(t, 400, agent["tok_in"])
	assert.EqualValues(t, 7, agent["tok_out"])
	assert.Equal(t, "gpt-6-sol", agent["model"])
	assert.Contains(t, agent, "cost_usd")
	assert.EqualValues(t, 10, h.api.eventsOf("codex-turn-end")[0]["tok_in"])
}

func TestFailedRequestEndsTheTurn(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", request("t1", "r0", "gpt-6-luna", tokensOf(10, 0, 0, 1)))
	h.hook("PostModelRequest", failed("t1", "r1", 1))
	assert.Empty(t, h.api.eventsOf("codex-turn-end"), "not before the grace period")
	h.grace()
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.Equal(t, "failed", ends[0]["reason"])
	assert.EqualValues(t, 10, ends[0]["tok_in"])
	assert.Contains(t, ends[0], "cost_usd", "a failed request without usage costs nothing")

	// Never a second turn end for that turn.
	h.hook("Stop", m{"turn_id": "t1"})
	h.hook("Interrupt", m{"turn_id": "t1"})
	h.hook("PostModelRequest", failed("t1", "r1", 2))
	h.grace()
	h.hook("SessionEnd", nil)
	assert.Len(t, h.api.eventsOf("codex-turn-end"), 1)
}

func TestRetriedRequestDoesNotEndTheTurn(t *testing.T) {
	for name, between := range map[string]struct {
		event   string
		payload m
	}{
		"retry succeeds": {"PostModelRequest", request("t1", "r1", "gpt-6-luna", tokensOf(10, 0, 0, 1))},
		"retry starts":   {"PreModelRequest", m{"turn_id": "t1", "attempt_number": 2}},
		"a tool runs":    {"PreToolUse", m{"turn_id": "t1", "tool_name": "Bash"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.hook("PostModelRequest", failed("t1", "r1", 1))
			h.hook(between.event, between.payload)
			h.grace()
			assert.Empty(t, h.api.eventsOf("codex-turn-end"))
			h.hook("Stop", m{"turn_id": "t1"})
			ends := h.api.eventsOf("codex-turn-end")
			require.Len(t, ends, 1)
			assert.NotContains(t, ends[0], "reason")
		})
	}
}

func TestPendingFailureIsFlushedByTheNextEvent(t *testing.T) {
	for _, next := range []string{"UserPromptSubmit", "SessionEnd", "Interrupt"} {
		t.Run(next, func(t *testing.T) {
			h := newHarness(t)
			h.hook("PostModelRequest", failed("t1", "r1", 1))
			turn := "t2"
			if next == "Interrupt" {
				turn = "t1"
			}
			h.hook(next, m{"turn_id": turn})
			h.grace()
			ends := h.api.eventsOf("codex-turn-end")
			require.Len(t, ends, 1)
			assert.NotEmpty(t, ends[0]["reason"])
		})
	}
}

func TestInterruptEndsTheTurn(t *testing.T) {
	h := newHarness(t)
	h.hook("Interrupt", nil) // nothing is open
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", request("t1", "r1", "gpt-6-luna", tokensOf(10, 0, 0, 1)))
	h.hook("Interrupt", nil) // no turn id: the open turn
	h.hook("Interrupt", nil)
	h.hook("Stop", m{"turn_id": "t1"})
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.Equal(t, "interrupted", ends[0]["reason"])
	assert.EqualValues(t, 10, ends[0]["tok_in"])
}

func TestStateIsPrivateAndPruned(t *testing.T) {
	h := newHarness(t)
	h.hook("PostModelRequest", request("t1", "r1", "gpt-6-luna", tokensOf(10, 0, 0, 1)))
	path := statePath("codex", "s1")
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm())
	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.EqualValues(t, 0o700, dir.Mode().Perm())

	old := time.Now().Add(-48 * time.Hour)
	require.NoError(t, os.Chtimes(path, old, old))
	h.hook("SessionStart", m{"session_id": "s2"})
	assert.NoFileExists(t, path)

	// No usage: only when the session ended is kept, for an event counted late.
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("SessionEnd", nil)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(data), `"turns"`)
}

func TestHostileSessionIDStaysInTheCacheDir(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"session_id": "../../../../escape", "turn_id": "t"})
	assert.Equal(t, filepath.Join(cacheDir(), "state"), filepath.Dir(statePath("codex", "../../x")))
	assert.NoFileExists(t, filepath.Join(h.home, "escape.json"))
}

func TestConcurrentRequestsAreAllCounted(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.hook("PostModelRequest", request("t1", "r"+string(rune('A'+i)), "gpt-6-luna", tokensOf(10, 0, 0, 1)))
		}()
	}
	wg.Wait()
	h.hook("Stop", m{"turn_id": "t1"})
	assert.EqualValues(t, 400, h.api.eventsOf("codex-turn-end")[0]["tok_in"])
}

func TestPrivateFieldsNeverLeave(t *testing.T) {
	h := newHarness(t)
	h.api.status["POST /triggers/"] = 500 // fill the failure log too
	private := m{
		"prompt":                 "PRIVATE_PROMPT",
		"last_assistant_message": "PRIVATE_ANSWER",
		"tool_response":          m{"output": "PRIVATE_RESPONSE"},
		"error":                  "PRIVATE_ERROR",
		"transcript_path":        "/PRIVATE_TRANSCRIPT",
		"turn_id":                "t1",
	}
	with := func(extra m) m {
		out := m{}
		for k, v := range private {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	commands := []any{
		"git commit -m PRIVATE_ARG",
		`TOKEN="PRIVATE_A PRIVATE_B" curl https://PRIVATE_URL`,
		`TOKEN=$(cat PRIVATE_FILE) curl`,
		`A=$'it\'s PRIVATE_C' PRIVATE_D`,
		`A=(x PRIVATE_E) make`,
		`bash -lc "PASS=PRIVATE_F psql -h PRIVATE_G"`,
		`bash -lc "echo $(PRIVATE_H)"`,
		`"PRIVATE_I secret"`,
		`>PRIVATE_J cat`,
		`(PRIVATE_K)`,
		`X=1 <PRIVATE_L cat`,
		`export KEY=PRIVATE_M`,
		"X='PRIVATE_N\nPRIVATE_O' env",
		[]string{"bash", "-lc", "deploy --token PRIVATE_P"},
		[]string{"PRIVATE_Q=1", "ls", "PRIVATE_R"},
		[]any{"ls", 4, "PRIVATE_S"},
		m{"nested": "PRIVATE_T"},
	}
	h.hook("SessionStart", with(nil))
	h.hook("UserPromptSubmit", with(nil))
	for _, c := range commands {
		h.hook("PreToolUse", with(m{"tool_name": "Bash", "tool_input": m{"command": c, "description": "PRIVATE_DESC"}}))
	}
	h.hook("PreToolUse", with(m{"tool_name": "apply_patch", "tool_input": m{"command": "*** Begin Patch PRIVATE_PATCH"}}))
	h.hook("PreToolUse", with(m{"tool_name": "mcp__s__t", "tool_input": m{"query": "PRIVATE_QUERY", "path": "PRIVATE_PATH"}}))
	h.hook("PostModelRequest", with(request("t1", "r1", "gpt-6-luna", tokensOf(10, 0, 0, 1))))
	h.hook("PostModelRequest", with(failed("t1", "r2", 1)))
	for _, p := range h.pending {
		assert.NotContains(t, string(p), "PRIVATE")
	}
	h.grace()
	h.hook("SubagentStop", with(m{"agent_id": "a"}))
	h.hook("Stop", with(nil))
	h.hook("SessionEnd", with(nil))

	sent := strings.Join(h.api.raw, "\n")
	require.Contains(t, sent, `"file":"git"`)
	require.Contains(t, h.failLog(), "HTTP 500")
	for where, content := range map[string]string{"server": sent, "files": h.files(), "fail log": h.failLog()} {
		assert.NotContains(t, content, "PRIVATE", where)
	}
	assert.NotContains(t, h.files(), testKey)
	assert.NotContains(t, h.failLog(), testKey)
}

// TestReplayCodexFixture replays real, sanitised Codex 0.179.0 payloads.
func TestReplayCodexFixture(t *testing.T) {
	h := newHarness(t)
	f, err := os.Open("testdata/codex.jsonl")
	require.NoError(t, err)
	defer f.Close()

	stops, failedTurns := map[string]bool{}, map[string]bool{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var line struct {
			Event   string          `json:"event"`
			Payload json.RawMessage `json:"payload"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &line))
		var p struct {
			Turn   string `json:"turn_id"`
			Status string `json:"status"`
		}
		require.NoError(t, json.Unmarshal(line.Payload, &p))
		if line.Event == "Stop" {
			stops[p.Turn] = true
		}
		if p.Status == "failed" {
			failedTurns[p.Turn] = true
		}
		var out strings.Builder
		h.runner.Handle("codex", line.Event, strings.NewReader(string(line.Payload)), &out)
		assert.Empty(t, out.String(), line.Event)
	}
	require.NoError(t, scanner.Err())
	h.grace()

	assert.Len(t, h.api.eventsOf("codex-session-start"), 5)
	assert.Len(t, h.api.eventsOf("codex-session-stop"), 8)
	assert.Len(t, h.api.eventsOf("codex-user-prompt"), 8)
	assert.Len(t, h.api.eventsOf("codex-tool-use"), 7)
	assert.Len(t, h.api.eventsOf("codex-agent-spawn"), 1)
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, stops, 6)
	require.Len(t, failedTurns, 2)
	assert.Len(t, ends, 8, "one per stopped turn and one per failed turn")

	agent := h.api.eventsOf("codex-agent-stop")[0]
	assert.EqualValues(t, (21542-20646)+(21651-20783), agent["tok_in"])
	assert.EqualValues(t, 103, agent["tok_out"])
	// The turn that spawned the subagent holds the main thread's requests only.
	var spawning map[string]any
	for _, e := range ends {
		if e["tok_out"] == float64(123+21+67+24) {
			spawning = e
		}
	}
	require.NotNil(t, spawning)
	assert.EqualValues(t, (20649-20560)+(20794-20646)+(20890-20791)+(20981-20836), spawning["tok_in"])
	assert.Contains(t, spawning, "cost_usd")
	assert.NotContains(t, strings.Join(h.api.raw, ""), "redacted")
	assert.NotContains(t, h.files(), "redacted")
}

func TestProgramName(t *testing.T) {
	for command, want := range map[string]string{
		"git status":                             "git",
		"/usr/bin/git log":                       "git",
		"FOO=bar BAZ='a b' make -j4":             "make",
		"A=1; B=2\nnpm test":                     "npm",
		"ls|wc":                                  "ls",
		"git\tstatus":                            "git",
		"go \\\ntest":                            "go",
		`bash -lc "cargo build --release"`:       "cargo",
		`/bin/zsh -c 'FOO=1 rg x'`:               "rg",
		`bash -e -c "pytest"`:                    "pytest",
		`bash script.sh arg`:                     "bash",
		`bash -lc "$(cat x)"`:                    "bash",
		`bash -lc "bash -c 'bash -c \"ls\"'"`:    "bash",
		`bash -lc "git commit -m \"$(cat m)\""`:  "git",
		`env FOO=1 cmd`:                          "env",
		"":                                       "",
		"   ":                                    "",
		"'git' status":                           "",
		`"unterminated`:                          "",
		"$SECRET arg":                            "",
		"..":                                     "",
		"FOO=bar":                                "",
		strings.Repeat("a", maxProgram+1) + " x": "",
	} {
		raw, err := json.Marshal(command)
		require.NoError(t, err)
		assert.Equal(t, want, programName(raw), "%q", command)
	}
	assert.Equal(t, "ls", programName(json.RawMessage(`["ls","-la"]`)))
	assert.Equal(t, "git", programName(json.RawMessage(`["bash","-lc","git push"]`)))
	assert.Equal(t, "", programName(json.RawMessage(`["my secret tool"]`)))
	assert.Equal(t, "", programName(json.RawMessage(`42`)))
	assert.Equal(t, "", programName(nil))
}

func TestNoSecondTurnEndAfterSessionEnd(t *testing.T) {
	h := newHarness(t)
	h.hook("Stop", m{"turn_id": "t1"})
	h.hook("PostModelRequest", request("t2", "r1", "gpt-6-luna", tokensOf(10, 0, 0, 1)))
	h.hook("SessionEnd", nil)
	assert.NotContains(t, h.files(), "gpt-6-luna", "no counter is left")
	h.hook("Stop", m{"turn_id": "t1"})
	h.hook("Stop", m{"turn_id": "t2"})
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 2, "t1, then t2 as abandoned")
	assert.Equal(t, "abandoned", ends[1]["reason"])
}

func TestConfigBrokenDuringTheGraceKeepsTheUsage(t *testing.T) {
	h := newHarness(t)
	p := luna("t1", "r1", 10)
	p["status"] = "failed" // billed all the same
	h.hook("PostModelRequest", p)
	h.write(".config/ostra/hooks.json", "{", 0o600)
	h.grace()
	assert.Empty(t, h.api.eventsOf("codex-turn-end"))

	h.config(nil)
	h.hook("SessionEnd", nil)
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.Equal(t, "failed", ends[0]["reason"])
	assert.EqualValues(t, 10, ends[0]["tok_in"])
}
