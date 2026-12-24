package hook

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// busy runs calls while another process holds the state lock: every hook gives
// up on it.
func busy(t *testing.T, h *harness, calls func()) {
	t.Helper()
	release := holdStateLock(t)
	h.runner.LockWait = time.Millisecond
	calls()
	h.runner.LockWait = 0
	release()
}

// late spools a request the way a hook started at `at` does when it only comes
// to write it now.
func late(t *testing.T, h *harness, payload m, at time.Time) {
	t.Helper()
	p := m{"session_id": "s1", "cwd": h.home}
	for k, v := range payload {
		p[k] = v
	}
	data, err := json.Marshal(p)
	require.NoError(t, err)
	in, ok := codex{}.Parse("PostModelRequest", data)
	require.True(t, ok)
	require.NoError(t, newRecord(codex{}, loadSettings(codex{}), in, at).write("codex"))
}

// drainNow runs the drain process, whether a hook asked for one or not.
func drainNow(h *harness) { h.runner.drain(codex{}, loadSettings(codex{})) }

func totals(t *testing.T, h *harness, slug string, ends int, in float64) []map[string]any {
	t.Helper()
	events := h.api.eventsOf(slug)
	require.Len(t, events, ends)
	assert.EqualValues(t, in, sumOf(h, slug, "tok_in"))
	return events
}

func TestRequestUnderABusyLockIsCounted(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	busy(t, h, func() { h.hook("PostModelRequest", luna("t1", "r1", 10)) })
	require.Len(t, h.drains, 1)
	h.hook("Stop", m{"turn_id": "t1"})
	h.drain()

	totals(t, h, "codex-turn-end", 1, 10)
	assert.Empty(t, spooled(""))
	assert.Empty(t, h.failLog())
}

func TestWholeTurnUnderABusyLock(t *testing.T) {
	h := newHarness(t)
	busy(t, h, func() {
		h.hook("UserPromptSubmit", m{"turn_id": "t1"})
		h.hook("PostModelRequest", luna("t1", "r1", 10))
		h.hook("PostModelRequest", subRequest("s1", 20))
		h.hook("SubagentStop", m{"turn_id": "t2", "agent_id": "a1", "agent_type": "default"})
		h.hook("Stop", m{"turn_id": "t1"})
		h.hook("SessionEnd", nil)
	})
	assert.Empty(t, h.api.eventsOf("codex-agent-stop"), "it goes with its usage")
	assert.Len(t, h.api.eventsOf("codex-user-prompt"), 1, "what needs no counter is not delayed")
	h.drain()

	totals(t, h, "codex-turn-end", 1, 10)
	agents := totals(t, h, "codex-agent-stop", 1, 20)
	assert.Equal(t, "default", agents[0]["agent_type"])
	assert.Len(t, h.api.eventsOf("codex-session-stop"), 1)
}

func TestRequestCountedAfterTheSessionEnd(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	before := time.Now()
	h.hook("SessionEnd", nil)
	late(t, h, luna("t1", "r1", 10), before)
	late(t, h, subRequest("s1", 20), before)
	drainNow(h)

	ends := totals(t, h, "codex-turn-end", 1, 10)
	assert.Equal(t, "abandoned", ends[0]["reason"])
	agents := totals(t, h, "codex-agent-stop", 1, 20)
	assert.Equal(t, "abandoned", agents[0]["reason"])
}

func TestRequestCountedAfterTheNextPrompt(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("Stop", m{"turn_id": "t1"})
	before := time.Now()
	h.hook("UserPromptSubmit", m{"turn_id": "t2"})
	late(t, h, luna("t1", "r1", 10), before)
	late(t, h, luna("t0", "r0", 5), before)
	drainNow(h)

	ends := totals(t, h, "codex-turn-end", 3, 15)
	assert.ElementsMatch(t, []any{nil, "continued", "abandoned"},
		[]any{ends[0]["reason"], ends[1]["reason"], ends[2]["reason"]})

	// The open turn is still the one of the last prompt.
	h.hook("PostModelRequest", luna("", "r2", 40))
	h.hook("Stop", m{"turn_id": "t2"})
	totals(t, h, "codex-turn-end", 4, 55)
}

func TestFailureCountedAfterItsRetry(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	before := time.Now()
	h.hook("PostModelRequest", luna("t1", "r1", 10))
	late(t, h, failed("t1", "r1", 1), before)
	drainNow(h)
	assert.Empty(t, h.pending, "the retry came after it")

	h.hook("Stop", m{"turn_id": "t1"})
	ends := totals(t, h, "codex-turn-end", 1, 10)
	assert.NotContains(t, ends[0], "reason")
}

func TestFailureAndRetryUnderABusyLock(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	busy(t, h, func() {
		h.hook("PostModelRequest", failed("t1", "r1", 1))
		h.hook("PostModelRequest", luna("t1", "r1", 10))
	})
	h.drain()
	h.grace()
	assert.Empty(t, h.api.eventsOf("codex-turn-end"))
	h.hook("Stop", m{"turn_id": "t1"})
	totals(t, h, "codex-turn-end", 1, 10)
}

func TestGraceRunsFromTheFailedRequest(t *testing.T) {
	h := newHarness(t)
	var slept []time.Duration
	h.runner.Sleep = func(d time.Duration) { slept = append(slept, d) }
	late(t, h, failed("t1", "r1", 1), time.Now().Add(-2*failGrace))
	drainNow(h)
	h.grace()

	assert.Equal(t, []time.Duration{0}, slept)
	assert.Len(t, h.api.eventsOf("codex-turn-end"), 1)
}

// A process that dies after it saved the counters leaves its records behind.
func TestRecordLeftByADeadDrainIsNotCountedAgain(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	// Without a request id, nothing but the record itself tells it was counted.
	busy(t, h, func() { h.hook("PostModelRequest", luna("t1", "", 10)) })
	paths := spooled("codex-")
	require.Len(t, paths, 1)
	data, err := os.ReadFile(paths[0])
	require.NoError(t, err)
	h.drain()
	for range 2 {
		require.NoError(t, os.WriteFile(paths[0], data, 0o600))
		drainNow(h)
		assert.Empty(t, spooled(""))
	}
	h.hook("Stop", m{"turn_id": "t1"})
	totals(t, h, "codex-turn-end", 1, 10)
}

func TestDrainGivesUpAndSaysSo(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	release := holdStateLock(t)
	h.runner.LockWait, h.runner.DrainWait = time.Millisecond, time.Millisecond
	h.hook("PostModelRequest", luna("t1", "r1", 10))
	h.drain()
	assert.Contains(t, h.failLog(), "state: lock busy, 1 events not counted yet")
	assert.Len(t, spooled(""), 1)

	// The next session start picks it up.
	release()
	h.runner.LockWait, h.runner.DrainWait = 0, 0
	h.hook("SessionStart", m{"session_id": "s2"})
	h.drain()
	assert.Empty(t, spooled(""))
	h.hook("Stop", m{"turn_id": "t1"})
	totals(t, h, "codex-turn-end", 1, 10)
}

func TestOneDrainPerAgent(t *testing.T) {
	h := newHarness(t)
	busy(t, h, func() { h.hook("PostModelRequest", luna("t1", "r1", 10)) })
	release := hold(t, filepath.Join(spoolDir(), ".lock"))
	h.drain() // another one runs: it leaves at once
	assert.Len(t, spooled(""), 1)
	release()
	drainNow(h)
	assert.Empty(t, spooled(""))
}

func TestOldRecordIsDroppedAndSaidSo(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	late(t, h, luna("t1", "r1", 10), time.Now().Add(-2*staleState))
	drainNow(h)
	assert.Contains(t, h.failLog(), "event older than a day not counted")

	late(t, h, luna("t1", "r2", 10), time.Now())
	old := time.Now().Add(-2 * staleState)
	require.NoError(t, os.Chtimes(spooled("")[0], old, old))
	h.hook("SessionStart", m{"session_id": "s2"})
	assert.Contains(t, h.failLog(), "1 events older than a day not counted")
	assert.Empty(t, spooled(""))
}

func TestSpoolIsPrivate(t *testing.T) {
	h := newHarness(t)
	h.runner.Spawn = func(data []byte) error {
		assert.NotContains(t, string(data), "topsecret")
		return nil
	}
	busy(t, h, func() {
		h.hook("UserPromptSubmit", m{"turn_id": "t1", "prompt": "topsecret prompt"})
		h.hook("PreToolUse", m{"turn_id": "t1", "tool_name": "Bash",
			"tool_input": m{"command": "curl -H topsecret example.com"}})
		h.hook("PreToolUse", m{"turn_id": "t1", "tool_name": "apply_patch",
			"tool_input": m{"command": "*** Begin Patch\n*** Add File: a.go\n+topsecret\n*** End Patch"}})
		h.hook("SubagentStop", m{"turn_id": "t1", "agent_id": "a1", "last_assistant_message": "topsecret"})
		h.hook("Stop", m{"turn_id": "t1", "last_assistant_message": "topsecret"})
	})
	assert.Len(t, spooled(""), 5)
	assert.NotContains(t, h.files(), "topsecret")
	assert.NotContains(t, h.files(), testKey)

	require.NoError(t, filepath.WalkDir(spoolDir(), func(path string, d fs.DirEntry, err error) error {
		require.NoError(t, err)
		info, err := d.Info()
		require.NoError(t, err)
		want := os.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
		}
		if !strings.HasSuffix(path, ".lock") {
			assert.Equal(t, want, info.Mode().Perm(), path)
		}
		return nil
	}))
}
