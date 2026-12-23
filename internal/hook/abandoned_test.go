package hook

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenTurnAndSubagentAreSentAtSessionEnd(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t2"})
	h.hook("SubagentStart", m{"turn_id": "t2", "agent_id": "a1", "agent_type": "default"})
	h.hook("PostModelRequest", luna("t2", "r1", 10))
	h.hook("PostModelRequest", subRequest("s1", 20))
	h.hook("SessionEnd", nil)

	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.Equal(t, "abandoned", ends[0]["reason"])
	assert.Equal(t, "PostModelRequest", ends[0]["tool"])
	assert.EqualValues(t, 10, ends[0]["tok_in"])
	assert.Contains(t, ends[0], "cost_usd")
	agents := h.api.eventsOf("codex-agent-stop")
	require.Len(t, agents, 1)
	assert.Equal(t, "abandoned", agents[0]["reason"])
	assert.Equal(t, "default", agents[0]["agent_type"])
	assert.EqualValues(t, 20, agents[0]["tok_in"])
	assert.Len(t, h.api.eventsOf("codex-session-stop"), 1)

	// Late events of what was flushed: nothing is sent twice.
	h.hook("PostModelRequest", luna("t2", "r1", 10))
	h.hook("PostModelRequest", subRequest("s1", 20))
	h.hook("Stop", m{"turn_id": "t2"})
	h.hook("SessionEnd", nil)
	assert.Len(t, h.api.eventsOf("codex-turn-end"), 1)
	assert.Len(t, h.api.eventsOf("codex-agent-stop"), 1)

	// Only new usage goes out, as for any ended turn or subagent.
	h.hook("PostModelRequest", luna("t2", "r2", 30))
	h.hook("PostModelRequest", subRequest("s2", 40))
	h.hook("SessionEnd", nil)
	ends, agents = h.api.eventsOf("codex-turn-end"), h.api.eventsOf("codex-agent-stop")
	require.Len(t, ends, 2)
	require.Len(t, agents, 2)
	assert.Equal(t, "continued", ends[1]["reason"])
	assert.EqualValues(t, 30, ends[1]["tok_in"])
	assert.Equal(t, "continued", agents[1]["reason"])
	assert.EqualValues(t, 40, agents[1]["tok_in"])
}

func TestNothingForAnOpenTurnWithoutUsage(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("SubagentStart", m{"turn_id": "t1", "agent_id": "a1", "agent_type": "default"})
	h.hook("UserPromptSubmit", m{"turn_id": "t2"})
	h.hook("SessionEnd", nil)
	assert.Empty(t, h.api.eventsOf("codex-turn-end"))
	assert.Empty(t, h.api.eventsOf("codex-agent-stop"))
}

func TestNextPromptSendsTheOlderTurnButNoSubagent(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", luna("t1", "r1", 10))
	h.hook("PostModelRequest", subRequest("s1", 20))
	h.hook("UserPromptSubmit", m{"turn_id": "t1"}) // same turn: it goes on
	h.hook("UserPromptSubmit", m{})                // no turn id: nothing to compare
	assert.Empty(t, h.api.eventsOf("codex-turn-end"))

	h.hook("UserPromptSubmit", m{"turn_id": "t2"})
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.Equal(t, "abandoned", ends[0]["reason"])
	assert.EqualValues(t, 10, ends[0]["tok_in"])
	assert.Empty(t, h.api.eventsOf("codex-agent-stop"), "a subagent may outlive the turn")

	h.hook("Stop", m{"turn_id": "t1"}) // late: nothing new
	assert.Len(t, h.api.eventsOf("codex-turn-end"), 1)
	h.hook("PostModelRequest", luna("t1", "r2", 30))
	h.hook("Stop", m{"turn_id": "t1"})
	ends = h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 2)
	assert.Equal(t, "continued", ends[1]["reason"])
	assert.EqualValues(t, 30, ends[1]["tok_in"])

	h.hook("PostModelRequest", subRequest("s2", 40))
	h.hook("SubagentStop", m{"turn_id": "t1", "agent_id": "a1"})
	h.hook("SessionEnd", nil)
	agents := h.api.eventsOf("codex-agent-stop")
	require.Len(t, agents, 1)
	assert.NotContains(t, agents[0], "reason")
	assert.EqualValues(t, 60, agents[0]["tok_in"])
}

func TestResumedSessionSendsWhatWasLeft(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", luna("t1", "r1", 10))
	// Killed: no SessionEnd.
	h.hook("SessionStart", m{"source": "resume"})
	h.hook("UserPromptSubmit", m{"turn_id": "t2"})
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.Equal(t, "abandoned", ends[0]["reason"])
}

func TestManyLeftoversAreAllSentInTime(t *testing.T) {
	h := newHarness(t)
	const agents = 600
	require.NoError(t, updateState("codex", "s1", time.Second, func(st *session) bool {
		set := loadSettings(codex{})
		for i := range maxTurns {
			st.turn(fmt.Sprintf("t%d", i)).Usage.add(Request{Model: "gpt-6-luna", Input: 1, Output: 1}, set)
		}
		for i := range agents {
			st.agent(fmt.Sprintf("a%d", i)).Usage.add(Request{Model: "gpt-6-luna", Input: 1, Output: 1}, set)
		}
		return false
	}))
	var jobs [][]byte
	h.runner.Spawn = func(data []byte) error {
		jobs = append(jobs, data)
		return nil
	}
	// The payload is complete only just before the read deadline.
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	go func() {
		time.Sleep(850 * time.Millisecond)
		_, _ = io.WriteString(w, endPayload)
	}()
	took := timed(t, h, "SessionEnd", r)
	t.Logf("%d jobs, %s", len(jobs), took)
	assert.Less(t, took, 2500*time.Millisecond)

	count := map[string]int{}
	for _, data := range jobs {
		assert.LessOrEqual(t, len(data), maxHandover, "a job fits in the pipe buffer")
		var j job
		require.NoError(t, json.Unmarshal(data, &j))
		for _, e := range j.Events {
			count[e.Slug]++
		}
	}
	assert.Equal(t, map[string]int{"codex-turn-end": maxTurns, "codex-agent-stop": agents, "codex-session-stop": 1}, count)
	assert.False(t, strings.Contains(h.failLog(), "state: "), h.failLog())
}

func TestRequestWithoutTurnIDJoinsTheOpenTurn(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", luna("", "r1", 10))
	h.hook("Stop", m{"turn_id": "t1"})
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.EqualValues(t, 10, ends[0]["tok_in"])
	assert.Empty(t, h.failLog())

	// No open turn: nothing to count it in, but it leaves a trace.
	h.hook("PostModelRequest", luna("", "r2", 20))
	h.hook("SessionEnd", nil)
	assert.Len(t, h.api.eventsOf("codex-turn-end"), 1)
	assert.Contains(t, h.failLog(), "request not counted")
	assert.NotContains(t, h.failLog(), "s1")
}

func TestEvictedTurnLosesNoUsage(t *testing.T) {
	h := newHarness(t)
	// One turn with unsent usage, then more turns than are kept.
	h.hook("PostModelRequest", luna("t0", "r0", 10))
	for i := 1; i <= maxTurns; i++ {
		h.hook("PreToolUse", m{"turn_id": fmt.Sprintf("t%d", i), "tool_name": "x"})
	}
	assert.Empty(t, h.api.eventsOf("codex-turn-end"), "a turn with nothing unsent goes first")

	// Now every turn has unsent usage.
	for i := maxTurns; i > 1; i-- { // t1 is gone
		h.hook("PostModelRequest", luna(fmt.Sprintf("t%d", i), fmt.Sprintf("r%d", i), 1))
	}
	assert.Empty(t, h.api.eventsOf("codex-turn-end"))
	h.hook("PostModelRequest", luna("last", "rl", 1))
	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 1)
	assert.Equal(t, "abandoned", ends[0]["reason"])
	assert.EqualValues(t, 10, ends[0]["tok_in"])

	h.hook("SessionEnd", nil)
	var sum float64
	for _, e := range h.api.eventsOf("codex-turn-end") {
		sum += e["tok_in"].(float64)
	}
	assert.EqualValues(t, 10+maxTurns, sum)
}
