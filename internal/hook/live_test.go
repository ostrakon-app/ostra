package hook

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// livePayloads reads testdata/codex-live.jsonl: payloads of a Codex 0.179.0 run
// against stubs, synthetic content, machine paths replaced by /fixture.
func livePayloads(t *testing.T) map[string][]json.RawMessage {
	f, err := os.Open("testdata/codex-live.jsonl")
	require.NoError(t, err)
	defer f.Close()
	out := map[string][]json.RawMessage{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		var line struct {
			Scenario string          `json:"scenario"`
			Payload  json.RawMessage `json:"payload"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &line))
		out[line.Scenario] = append(out[line.Scenario], line.Payload)
	}
	require.NoError(t, scanner.Err())
	return out
}

// summary is one event: its slug, then what the scenarios differ on.
func summary(e sent) string {
	out := strings.TrimPrefix(e.Slug, "codex-")
	for _, key := range []string{"tool", "file", "session_source", "reason", "tok_out"} {
		if v, ok := e.Meta[key]; ok {
			out += fmt.Sprintf(" %s=%v", key, v)
		}
	}
	if _, ok := e.Meta["cost_usd"]; ok {
		out += " cost"
	}
	return out
}

func TestLivePayloads(t *testing.T) {
	const (
		start = "session-start tool=SessionStart file= session_source=startup"
		again = "session-start tool=SessionStart file= session_source=resume"
		user  = "user-prompt tool=UserPromptSubmit file="
		stop  = "session-stop tool=SessionEnd file= reason=other"
	)
	// end is the end of a turn that made n requests.
	end := func(n int) string { return fmt.Sprintf("turn-end tool=Stop file= tok_out=%d cost", n*500) }
	want := map[string][]string{
		"shell":       {start, user, "tool-use tool=Bash file=env", "tool-use tool=Bash file=ls", end(3), stop},
		"apply_patch": {start, user, "tool-use tool=apply_patch file=patched-5.txt", end(2), stop},
		"mcp": {start, user, "tool-use tool=mcp__stub__echo file=", "mcp-tool-use tool=mcp__stub__echo file=",
			end(2), stop},
		// The failed attempt is not billed and the retry ends nothing.
		"retry": {start, user, end(1), stop},
		// Every attempt failed and no Stop followed.
		"failure": {start, user, "turn-end tool=PostModelRequest file= reason=failed", stop},
		// The compaction request is counted in the turn it precedes.
		"compaction": {start, user, end(1), stop, again, user, end(1), stop,
			"compact tool=PreCompact file=", again,
			"session-start tool=SessionStart file= session_source=compact", user, end(2), stop},
		// The cancelled request has no usage: neither tokens nor cost are claimed.
		"interrupt": {start, user, "turn-end tool=Interrupt file= reason=interrupted", stop},
		// The turn went on after its Stop: a second end, with only what is new.
		"continuation": {start, user, end(1),
			"turn-end tool=Stop file= reason=continued tok_out=500 cost", stop},
	}
	payloads := livePayloads(t)
	require.Len(t, payloads, len(want))
	for name, events := range want {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			for _, payload := range payloads[name] {
				var p struct {
					Event string `json:"hook_event_name"`
				}
				require.NoError(t, json.Unmarshal(payload, &p))
				h.runner.Handle("codex", p.Event, strings.NewReader(string(payload)), &strings.Builder{})
			}
			h.grace()
			var got []string
			for _, e := range h.api.events {
				got = append(got, summary(e))
			}
			assert.Equal(t, events, got)
			sent := strings.Join(h.api.raw, "\n") + h.files() + h.failLog()
			for _, text := range []string{"*** ", "+hello", "FOO=bar", "ls -a", "[[", "done "} {
				assert.NotContains(t, sent, text)
			}
		})
	}
}
