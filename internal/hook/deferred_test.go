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
	lateEvent(t, h, "PostModelRequest", payload, at)
}

func lateEvent(t *testing.T, h *harness, event string, payload m, at time.Time) {
	t.Helper()
	p := m{"session_id": "s1", "cwd": h.home}
	for k, v := range payload {
		p[k] = v
	}
	data, err := json.Marshal(p)
	require.NoError(t, err)
	in, ok := codex{}.Parse(event, data)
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

// readOnly makes dir refuse new and removed files until release is called.
func readOnly(t *testing.T, dir string) (release func()) {
	t.Helper()
	require.NoError(t, os.Chmod(dir, 0o500))
	release = func() { require.NoError(t, os.Chmod(dir, 0o700)) }
	t.Cleanup(release)
	if f, err := os.CreateTemp(dir, "probe-*"); err == nil {
		require.NoError(t, f.Close())
		require.NoError(t, os.Remove(f.Name()))
		t.Skip("permissions do not apply here")
	}
	return release
}

func TestFailureIsNotConfirmedWhenItsRetryIsOnlySpooled(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", failed("t1", "r1", 1))
	require.Len(t, h.pending, 1)
	busy(t, h, func() { h.hook("PostModelRequest", luna("t1", "r1", 10)) })
	require.Len(t, spooled(""), 1)

	h.grace() // the drain has not run
	assert.Empty(t, h.api.eventsOf("codex-turn-end"))
	h.hook("Stop", m{"turn_id": "t1"})
	ends := totals(t, h, "codex-turn-end", 1, 10)
	assert.NotContains(t, ends[0], "reason")
}

func TestDrainCountsWhatIsSpooledDuringItsPass(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	busy(t, h, func() {
		h.hook("PostModelRequest", luna("t1", "r1", 10))
		h.hook("Stop", m{"turn_id": "t1"})
	})
	spawn, written := h.runner.Spawn, false
	h.runner.Spawn = func(data []byte) error {
		if !written { // while the drain lock is held
			written = true
			late(t, h, luna("t1", "r2", 20), time.Now())
		}
		return spawn(data)
	}
	drainNow(h)

	require.True(t, written)
	assert.Empty(t, spooled(""))
	h.hook("SessionEnd", nil)
	totals(t, h, "codex-turn-end", 2, 30)
}

func TestEventIsCountedWhenItCannotBeSpooled(t *testing.T) {
	h := newHarness(t)
	// A file where the spool directory goes: no record can be written.
	require.NoError(t, os.MkdirAll(cacheDir(), 0o700))
	require.NoError(t, os.WriteFile(spoolDir(), nil, 0o600))
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", luna("t1", "r1", 10))
	h.hook("Stop", m{"turn_id": "t1"})

	totals(t, h, "codex-turn-end", 1, 10)
	assert.Contains(t, h.failLog(), "state: spool: ")
}

// The time of the last flush does not go back when an older one is counted late.
func TestLatePromptLeavesTheLastFlush(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	first := time.Now()
	second := time.Now()
	h.hook("UserPromptSubmit", m{"turn_id": "t3"})
	lateEvent(t, h, "UserPromptSubmit", m{"turn_id": "t2"}, first)
	late(t, h, luna("t0", "r0", 10), second)
	drainNow(h)

	ends := totals(t, h, "codex-turn-end", 1, 10)
	assert.Equal(t, "abandoned", ends[0]["reason"])
}

func TestDrainStopsWhenRecordsCannotBeRemoved(t *testing.T) {
	if !spooling {
		t.Skip("nothing is spooled here")
	}
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	busy(t, h, func() {
		h.hook("PostModelRequest", luna("t1", "r1", 10))
		h.hook("Stop", m{"turn_id": "t1"})
	})
	h.write(".cache/ostra/hook/spool/.lock", "", 0o600)
	h.write(".cache/ostra/hook/spool/"+spoolPrefix("codex", "s1")+"0-broken.json", "{", 0o600)
	release := readOnly(t, spoolDir())
	h.runner.DrainWait = 5 * time.Second
	start := time.Now()
	drainNow(h)

	assert.Less(t, time.Since(start), h.runner.DrainWait)
	// One pass reads it twice: to find its session, then to count that session.
	assert.Equal(t, 2, strings.Count(h.failLog(), "unreadable event not counted"))
	assert.Contains(t, h.failLog(), "state: 3 spooled events cannot be removed")
	totals(t, h, "codex-turn-end", 1, 10)

	// Counted once, however often they are read again.
	release()
	drainNow(h)
	assert.Empty(t, spooled(""))
	totals(t, h, "codex-turn-end", 1, 10)
}

func TestEventKeptWhenTheStateCannotBeWritten(t *testing.T) {
	if !spooling {
		t.Skip("nothing is spooled here")
	}
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	release := readOnly(t, filepath.Dir(statePath("codex", "s1")))
	h.hook("PostModelRequest", luna("t1", "r1", 10))
	h.hook("PostModelRequest", subRequest("s1", 20))
	h.hook("SubagentStop", m{"turn_id": "t2", "agent_id": "a1", "agent_type": "default"})
	assert.Len(t, spooled(""), 3)
	assert.Empty(t, h.api.eventsOf("codex-agent-stop"), "it goes with its usage")
	assert.Empty(t, h.drains)

	release()
	h.hook("Stop", m{"turn_id": "t1"})
	assert.Empty(t, spooled(""))
	totals(t, h, "codex-turn-end", 1, 10)
	totals(t, h, "codex-agent-stop", 1, 20)
}
