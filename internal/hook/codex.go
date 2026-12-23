package hook

import (
	"encoding/json"
	"errors"
	"strings"
)

type codex struct{}

func (codex) Name() string        { return "codex" }
func (codex) Source() string      { return "codex" }
func (codex) TurnEndSlug() string { return "codex-turn-end" }

func (codex) AgentStopSlug() string { return "codex-agent-stop" }

func (codex) RequestEvent() string { return "PostModelRequest" }

func (codex) LongContext() int64 { return 272_000 }

// codexSampling is the kind of the requests of the conversation itself.
const codexSampling = "sampling"

func (codex) Slugs() []string {
	return []string{"codex-session-start", "codex-session-stop", "codex-user-prompt", "codex-tool-use",
		"codex-mcp-tool-use", "codex-agent-spawn", "codex-agent-stop", "codex-compact", "codex-turn-end"}
}

func (codex) Group() (string, string, string) { return "Codex", "bot", "#10a37f" }

func (codex) Reply(_, message string) []byte {
	if message == "" {
		return nil
	}
	out, _ := json.Marshal(map[string]string{"systemMessage": message})
	return append(out, '\n')
}

// codexPayload is the allowlist of what is read from a Codex hook payload.
// prompt, last_assistant_message, tool_response and error have no field here, so
// they are never decoded.
type codexPayload struct {
	SessionID     string          `json:"session_id"`
	TurnID        string          `json:"turn_id"`
	ThreadID      string          `json:"thread_id"`
	RequestID     string          `json:"request_id"`
	AttemptNumber int             `json:"attempt_number"`
	Kind          string          `json:"kind"`
	AgentID       string          `json:"agent_id"`
	AgentType     string          `json:"agent_type"`
	CWD           string          `json:"cwd"`
	Model         string          `json:"model"`
	Source        string          `json:"source"`
	Reason        string          `json:"reason"`
	ToolName      string          `json:"tool_name"`
	ToolInput     json.RawMessage `json:"tool_input"`
	Status        string          `json:"status"`
	TokenUsage    *struct {
		Input      int64 `json:"input_tokens"`
		Cached     int64 `json:"cached_input_tokens"`
		CacheWrite int64 `json:"cache_write_input_tokens"`
		Output     int64 `json:"output_tokens"`
	} `json:"token_usage"`
}

var codexShellTools = map[string]bool{
	"Bash": true, "bash": true, "shell": true, "shell_command": true,
	"exec_command": true, "local_shell": true, "unified_exec": true,
}

func (c codex) Parse(event string, payload []byte) (Input, bool) {
	if !isJSONObject(payload) {
		return Input{}, false
	}
	var p codexPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		// A field of an unexpected type leaves the others decoded.
		var typeErr *json.UnmarshalTypeError
		if !errors.As(err, &typeErr) {
			return Input{}, false
		}
	}
	in := Input{
		Event: event, Session: p.SessionID, Turn: p.TurnID, Agent: p.AgentID,
		AgentType: p.AgentType, Tool: p.ToolName, CWD: p.CWD,
	}
	one := func(kind Kind, slug string) {
		in.Kind, in.Slugs = kind, []string{slug}
	}
	switch event {
	case "SessionStart":
		one(KindSessionStart, "codex-session-start")
		in.SessionSource = p.Source
	case "SessionEnd":
		one(KindSessionEnd, "codex-session-stop")
		in.Reason = p.Reason
	case "UserPromptSubmit":
		one(KindPrompt, "codex-user-prompt")
	case "PreToolUse":
		one(KindToolUse, "codex-tool-use")
		if strings.HasPrefix(p.ToolName, "mcp__") {
			in.Slugs = append(in.Slugs, "codex-mcp-tool-use")
		}
		in.File, in.Program = codexToolTarget(p.ToolName, p.ToolInput, p.CWD)
		in.Skill = codexSkill(p.ToolName, p.ToolInput)
	case "SubagentStart":
		one(KindAgentStart, "codex-agent-spawn")
	case "SubagentStop":
		one(KindAgentStop, "codex-agent-stop")
	case "PreCompact":
		one(KindCompact, "codex-compact")
	case "Stop":
		in.Kind = KindTurnEnd
	case "Interrupt":
		in.Kind = KindInterrupt
	case "PostModelRequest":
		in.Kind = KindModelRequest
		r := Request{ID: p.RequestID, Attempt: p.AttemptNumber, Model: p.Model, NoUsage: p.TokenUsage == nil}
		if u := p.TokenUsage; u != nil {
			r.Input, r.CachedInput, r.CacheWrite, r.Output = u.Input, u.Cached, u.CacheWrite, u.Output
		}
		main := p.Kind == "" || p.Kind == codexSampling
		// A failure of another request says nothing about the turn.
		if p.Status == "failed" && !main && p.TokenUsage == nil {
			return Input{}, false
		}
		// A failed request without usage is not billed: nothing to count.
		in.Failed = main && p.Status == "failed" && p.AgentID == "" && (p.ThreadID == "" || p.ThreadID == p.SessionID)
		if p.Status != "failed" || p.TokenUsage != nil {
			in.Requests = []Request{r}
		}
	case "PreModelRequest", "PostToolUse", "PermissionRequest":
		in.Kind = KindActivity
	default:
		return Input{}, false
	}
	return in, true
}

// codexSkill returns the skill name of a Skill tool call. The input of any
// other tool is not read: a "skill" argument there may be anything.
func codexSkill(tool string, raw json.RawMessage) string {
	var in struct {
		Skill string `json:"skill"`
	}
	if tool != "Skill" || json.Unmarshal(raw, &in) != nil {
		return ""
	}
	return in.Skill
}

// codexPatchTool edits files. Its "command" is the patch, not a shell command.
const codexPatchTool = "apply_patch"

// codexToolTarget returns the file a tool works on, or the program name of a
// shell command. Nothing else of the tool input leaves this function.
func codexToolTarget(tool string, raw json.RawMessage, cwd string) (file, program string) {
	var in map[string]json.RawMessage
	if json.Unmarshal(raw, &in) != nil {
		return "", ""
	}
	if codexShellTools[tool] {
		cmd := in["command"]
		if cmd == nil {
			cmd = in["cmd"]
		}
		return "", programName(cmd)
	}
	if tool == codexPatchTool {
		return patchedFile(in["command"], cwd), ""
	}
	for _, key := range []string{"file_path", "notebook_path"} {
		var s string
		if json.Unmarshal(in[key], &s) == nil && s != "" {
			return s, ""
		}
	}
	return "", ""
}
