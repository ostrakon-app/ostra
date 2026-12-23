// Package hook is the telemetry core behind `ostra hook <agent> <event>`: the
// part every coding agent plugin shares (config, privacy, trigger resolution,
// usage and cost, delivery). What differs per agent sits behind Adapter.
package hook

// Kind is what a hook event means to the core, whatever the agent calls it.
type Kind int

const (
	// KindActivity sends nothing: it only shows that the turn goes on.
	KindActivity Kind = iota
	KindSessionStart
	KindSessionEnd
	KindPrompt
	KindToolUse
	KindAgentStart
	KindAgentStop
	KindCompact
	// KindTurnEnd is the agent's own end of turn.
	KindTurnEnd
	// KindModelRequest is one finished model request: usage is accumulated.
	KindModelRequest
	// KindInterrupt ends the turn on a user interruption.
	KindInterrupt
)

// Input is one hook payload reduced to what the core may use. An adapter never
// copies prompts, assistant messages, tool inputs or outputs, or error text
// into it: a shell command is already reduced to its program name.
type Input struct {
	Kind Kind
	// Slugs are the triggers the event is sent to. The turn-end events use the
	// adapter's TurnEndSlug instead.
	Slugs []string

	Event   string // the agent's own event name
	Session string
	Turn    string
	Agent   string // subagent id, "" on the main thread

	AgentType     string
	Tool          string
	CWD           string
	SessionSource string
	Reason        string
	// Skill is the skill a tool runs, Label a name the adapter gives to what the
	// event works on. Sent as `skill` and `label` when not empty.
	Skill string
	Label string

	// File is a file path the tool works on, Program the program name of a
	// shell command. At most one is set.
	File    string
	Program string

	// Requests are the model requests this event reports. An agent that gives
	// usage per request fills one on KindModelRequest; an agent whose usage is
	// read from a transcript can fill them all on the turn or agent end.
	Requests []Request
	// Failed marks a failed model request of the main thread.
	Failed bool
}

// Request is the token usage of one model request.
type Request struct {
	ID      string
	Attempt int
	Model   string
	// NoUsage: the request reported no token count.
	NoUsage bool
	// Input counts every input token, cached and cache write included.
	Input       int64
	CachedInput int64
	CacheWrite  int64
	Output      int64
}

// Adapter is what one coding agent brings.
type Adapter interface {
	// Name is the agent's name on the command line and in hooks.json.
	Name() string
	// Source is the `source` metadata of every event.
	Source() string
	// Slugs lists every trigger the agent uses, for the resolver.
	Slugs() []string
	TurnEndSlug() string
	// AgentStopSlug is the trigger of a subagent that never stopped.
	AgentStopSlug() string
	// RequestEvent is the event name of the usage sent without a hook event of
	// its own: a failed or leftover turn.
	RequestEvent() string
	// LongContext is the input token count above which a request is billed at
	// the long context rates, 0 when there is no such tier.
	LongContext() int64
	// Group is the default group of the triggers, with its icon and color.
	Group() (name, icon, color string)
	// Prices is the built-in price table.
	Prices() PriceTable
	// Parse reads a payload. ok is false for an unknown event, one to ignore, or
	// a payload that is not a JSON object.
	Parse(event string, payload []byte) (in Input, ok bool)
	// Reply is what the hook prints for the agent: message is a warning to
	// show, "" when there is none. nil prints nothing.
	Reply(event, message string) []byte
}

// adapters lists the supported agents. None can be named "setup", which is the
// subcommand of `ostra hook`.
var adapters = map[string]Adapter{"codex": codex{}}
