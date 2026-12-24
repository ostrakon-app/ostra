package hook

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sumOf adds a field over every event of a trigger.
func sumOf(h *harness, slug, field string) float64 {
	total := 0.0
	for _, e := range h.api.eventsOf(slug) {
		v, _ := e[field].(float64)
		total += v
	}
	return total
}

func luna(turn, id string, in int) m { return request(turn, id, "gpt-6-luna", tokensOf(in, 0, 0, 1)) }

func TestContinuedTurnCountsEveryRequestOnce(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", luna("t1", "r1", 10))
	h.hook("Stop", m{"turn_id": "t1"})
	// Another Stop hook made Codex go on.
	h.hook("PostModelRequest", luna("t1", "r2", 20))
	h.hook("PostModelRequest", luna("t1", "r1", 10)) // already counted
	h.hook("Stop", m{"turn_id": "t1"})
	h.hook("Stop", m{"turn_id": "t1"}) // nothing new

	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 2)
	assert.NotContains(t, ends[0], "reason")
	assert.EqualValues(t, 10, ends[0]["tok_in"])
	assert.Equal(t, "continued", ends[1]["reason"])
	assert.EqualValues(t, 20, ends[1]["tok_in"])
	assert.EqualValues(t, 1, ends[1]["tok_out"])
	assert.InDelta(t, 0.000003, ends[1]["cost_usd"], 1e-9) // 20*0.10 + 1*0.50, rounded
}

func TestLeftoverOfAClosedTurnIsFlushed(t *testing.T) {
	for _, next := range []string{"UserPromptSubmit", "SessionEnd"} {
		for _, first := range []string{"Stop", "Interrupt"} {
			t.Run(first+" then "+next, func(t *testing.T) {
				h := newHarness(t)
				h.hook("UserPromptSubmit", m{"turn_id": "t1"})
				h.hook(first, m{"turn_id": "t1"})
				h.hook("PostModelRequest", luna("t1", "r1", 20))
				h.hook(next, m{"turn_id": "t2"})
				h.hook("Stop", m{"turn_id": "t1"}) // late: nothing new

				ends := h.api.eventsOf("codex-turn-end")
				require.Len(t, ends, 2)
				assert.Equal(t, "continued", ends[1]["reason"])
				assert.Equal(t, "PostModelRequest", ends[1]["tool"])
				assert.EqualValues(t, 20, ends[1]["tok_in"])
			})
		}
	}
}

func TestRequestAfterAWronglyClosedTurnIsCounted(t *testing.T) {
	h := newHarness(t)
	h.hook("UserPromptSubmit", m{"turn_id": "t1"})
	h.hook("PostModelRequest", luna("t1", "r0", 10))
	h.hook("PostModelRequest", failed("t1", "r1", 1))
	h.grace()
	h.hook("PostModelRequest", luna("t1", "r1", 30)) // the retry came late
	h.hook("Stop", m{"turn_id": "t1"})

	ends := h.api.eventsOf("codex-turn-end")
	require.Len(t, ends, 2)
	assert.Equal(t, "failed", ends[0]["reason"])
	assert.EqualValues(t, 10, ends[0]["tok_in"])
	assert.Equal(t, "continued", ends[1]["reason"])
	assert.EqualValues(t, 30, ends[1]["tok_in"])
}

// The totals do not depend on who gets the lock in time: "free" leaves it to the
// hooks, "held" has every one of them give up.
func TestConcurrentStopsCountEveryRequestOnce(t *testing.T) {
	for _, lock := range []string{"free", "held"} {
		t.Run(lock, func(t *testing.T) {
			h := newHarness(t)
			h.hook("UserPromptSubmit", m{"turn_id": "t1"})
			release := func() {}
			if lock == "held" {
				release = holdStateLock(t)
				h.runner.LockWait = time.Millisecond
			}
			var wg sync.WaitGroup
			for i := range 30 {
				wg.Add(2)
				go func() {
					defer wg.Done()
					h.hook("PostModelRequest", luna("t1", "r"+string(rune('A'+i)), 10))
				}()
				go func() {
					defer wg.Done()
					h.hook("Stop", m{"turn_id": "t1"})
				}()
			}
			wg.Wait()
			release()
			h.runner.LockWait = 0
			h.drain()
			h.hook("SessionEnd", nil)
			h.drain()
			assert.EqualValues(t, 300, sumOf(h, "codex-turn-end", "tok_in"))
			assert.EqualValues(t, 30, sumOf(h, "codex-turn-end", "tok_out"))
		})
	}
}

func subRequest(id string, in int) m {
	r := luna("t2", id, in)
	r["agent_id"], r["thread_id"] = "a1", "a1"
	return r
}

func TestContinuedSubagentCountsEveryRequestOnce(t *testing.T) {
	h := newHarness(t)
	stop := m{"turn_id": "t2", "agent_id": "a1", "agent_type": "default"}
	h.hook("PostModelRequest", subRequest("r1", 10))
	h.hook("SubagentStop", stop)
	h.hook("PostModelRequest", subRequest("r2", 20))
	h.hook("PostModelRequest", subRequest("r1", 10))
	h.hook("SubagentStop", stop)
	h.hook("PostModelRequest", subRequest("r3", 40))
	h.hook("UserPromptSubmit", m{"turn_id": "t3"})
	h.hook("SessionEnd", nil)

	ends := h.api.eventsOf("codex-agent-stop")
	require.Len(t, ends, 3)
	assert.NotContains(t, ends[0], "reason")
	assert.EqualValues(t, 10, ends[0]["tok_in"])
	assert.Equal(t, "continued", ends[1]["reason"])
	assert.EqualValues(t, 20, ends[1]["tok_in"])
	assert.Equal(t, "continued", ends[2]["reason"])
	assert.EqualValues(t, 40, ends[2]["tok_in"])
	assert.Equal(t, "default", ends[2]["agent_type"])
	assert.Equal(t, "SubagentStop", ends[2]["tool"])
}

func TestOnlyASamplingFailureEndsTheTurn(t *testing.T) {
	for kind, want := range map[string]int{"sampling": 1, "": 1, "compaction": 0} {
		t.Run(kind, func(t *testing.T) {
			h := newHarness(t)
			h.hook("UserPromptSubmit", m{"turn_id": "t1"})
			p := failed("t1", "r1", 1)
			p["kind"] = kind
			h.hook("PostModelRequest", p)
			h.grace()
			assert.Len(t, h.api.eventsOf("codex-turn-end"), want)
		})
	}

	// Another failure does not cancel the pending one either.
	h := newHarness(t)
	h.hook("PostModelRequest", failed("t1", "r1", 1))
	other := failed("t1", "r2", 1)
	other["kind"] = "compaction"
	h.hook("PostModelRequest", other)
	h.grace()
	assert.Len(t, h.api.eventsOf("codex-turn-end"), 1)
}

func TestMissingCreateScopeIsReportedAtNextStart(t *testing.T) {
	h := newHarness(t)
	h.api.status["POST /triggers"] = 403
	h.hook("UserPromptSubmit", m{"turn_id": "t"})
	msg := systemMessage(t, h.hook("SessionStart", m{"session_id": "next"}))
	assert.Contains(t, msg, "trigger:create scope (403 on create)")
	assert.NotContains(t, msg, "trigger:hit")
	assert.Empty(t, h.hook("SessionStart", m{"session_id": "next"}), "once per session")
}

func TestSkillAndLabel(t *testing.T) {
	h := newHarness(t)
	h.hook("PreToolUse", m{"turn_id": "t1", "tool_name": "Skill", "tool_input": m{"skill": "review"}})
	h.hook("PreToolUse", m{"turn_id": "t1", "tool_name": "mcp__s__t", "tool_input": m{"skill": "PRIVATE"}})
	uses := h.api.eventsOf("codex-tool-use")
	require.Len(t, uses, 2)
	assert.Equal(t, "review", uses[0]["skill"])
	assert.NotContains(t, uses[1], "skill")
	assert.NotContains(t, uses[0], "label")

	s := loadSettings(codex{})
	meta := metadata(codex{}, s, Input{Skill: "review", Label: "vault"}, "x")
	assert.Equal(t, "review", meta["skill"])
	assert.Equal(t, "vault", meta["label"])
}
