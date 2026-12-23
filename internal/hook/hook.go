package hook

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// maxPayload bounds the stdin read. A tool input can be large; a payload
	// over the cap is truncated, so invalid JSON, and ignored.
	maxPayload = 8 << 20
	// failGrace is how long a failed model request waits for a retry before it
	// ends the turn.
	failGrace = 30 * time.Second

	// The hook never blocks its agent, which may kill it after 3 s: these bound
	// every wait of the hook process.
	stdinWait = 900 * time.Millisecond
	lockWait  = 900 * time.Millisecond
	// LogWait bounds the wait for the failure log lock.
	LogWait = 100 * time.Millisecond
	// startBudget is what SessionStart may take before its API probe gives up,
	// every earlier wait included.
	startBudget = 2200 * time.Millisecond
	// maxHandover keeps a job under the 64 KiB a pipe buffers, so that handing
	// it over does not wait for the delivery process to read it.
	maxHandover = 60 << 10
)

// Runner runs the hook. The zero value of a field takes the default.
type Runner struct {
	// Spawn starts a detached process that runs Deliver on job.
	Spawn     func(job []byte) error
	UserAgent string
	FailGrace time.Duration
	Sleep     func(time.Duration)
}

// job is what the hook process hands to the delivery process: events already
// reduced to their metadata, never the payload, never the key.
type job struct {
	Agent  string     `json:"agent"`
	Events []jobEvent `json:"events"`
	// Confirm: send Events (one turn end) only if the turn still waits on this
	// failure after the grace period.
	Confirm *confirm `json:"confirm,omitempty"`
}

type jobEvent struct {
	Slug string         `json:"slug"`
	Meta map[string]any `json:"meta"`
}

type confirm struct {
	Session string `json:"session"`
	Turn    string `json:"turn"`
	Fail    int    `json:"fail"`
}

// Handle processes one hook call. It does no network request, except the
// configuration check of SessionStart, and reports nothing to the caller.
func (r *Runner) Handle(agent, event string, stdin io.Reader, stdout io.Writer) {
	deadline := time.Now().Add(startBudget)
	a, ok := adapters[agent]
	if !ok || stdin == nil {
		return
	}
	payload, err := readPayload(stdin)
	if err != nil {
		s := loadSettings(a)
		s.logWait = LogWait
		s.logFailure("-", "stdin: "+err.Error())
		return
	}
	in, ok := a.Parse(event, payload)
	if !ok {
		// Some agents expect an answer whatever they sent.
		if reply := a.Reply(event, ""); reply != nil {
			_, _ = stdout.Write(reply)
		}
		return
	}
	s := loadSettings(a)
	s.logWait = LogWait
	if in.Kind == KindSessionStart {
		prune(time.Now())
	}

	if s.ready() {
		r.emit(a, s, in)
	}

	message := ""
	if in.Kind == KindSessionStart {
		message = r.check(a, s, in.Session, deadline)
	}
	if reply := a.Reply(event, message); reply != nil {
		_, _ = stdout.Write(reply)
	}
}

// readPayload reads the first JSON value of stdin, without waiting for the end
// of the stream: an agent may leave the pipe open. Anything that is not JSON
// gives an empty payload, and only a read that outlives stdinWait is an error.
// The reader is then abandoned: the process ends with the hook.
func readPayload(stdin io.Reader) ([]byte, error) {
	done := make(chan json.RawMessage, 1)
	go func() {
		var raw json.RawMessage
		if json.NewDecoder(io.LimitReader(stdin, maxPayload)).Decode(&raw) != nil {
			raw = nil
		}
		done <- raw
	}()
	select {
	case raw := <-done:
		return raw, nil
	case <-time.After(stdinWait):
		return nil, errors.New("timed out")
	}
}

// turnEnd builds the turn end event of an input.
func turnEnd(a Adapter, s *settings, in Input, reason string, u *usage) jobEvent {
	in.Reason, in.Tool, in.Program, in.File, in.Skill = reason, "", "", "", ""
	slug := a.TurnEndSlug()
	m := metadata(a, s, in, slug)
	addContext(m, in.CWD)
	u.addTo(m, s.noCost)
	return jobEvent{slug, m}
}

func (r *Runner) emit(a Adapter, s *settings, in Input) {
	// A turn that failed or went on is flushed by a later event, under the name
	// of a model request.
	flush := in
	flush.Event, flush.Agent, flush.AgentType, flush.SessionSource, flush.Label = a.RequestEvent(), "", "", "", ""

	var ends []jobEvent
	var agentUsage *usage
	var continued bool
	var waiting *confirm
	var uncounted bool

	var err error
	if in.Kind != KindSessionStart {
		apply := func(st *session) bool {
			main := in.Agent == ""
			turnID := cut(in.Turn, 128)
			switch in.Kind {
			case KindPrompt, KindSessionEnd:
				except := ""
				if in.Kind == KindPrompt {
					except = turnID
				}
				ends = flushSession(a, s, st, flush, except, in.Kind == KindSessionEnd)
				if in.Kind == KindSessionEnd {
					return st.end()
				}
			case KindAgentStop:
				g := st.agent(cut(in.Agent, 128))
				for _, req := range in.Requests {
					g.Usage.add(req, s)
				}
				continued = in.Agent != "" && g.Closed && g.Usage.pending()
				g.Closed, g.Event, g.Type, g.Slugs = true, cut(in.Event, 100), cut(in.AgentType, 100), in.Slugs
				agentUsage = g.Usage.take()
			}

			if !main {
				if in.Kind == KindAgentStart && in.AgentType != "" {
					// A subagent that never stops is sent with its type.
					st.agent(cut(in.Agent, 128)).Type = cut(in.AgentType, 100)
				}
				if len(in.Requests) > 0 && in.Kind == KindModelRequest {
					g := st.agent(cut(in.Agent, 128))
					for _, req := range in.Requests {
						g.Usage.add(req, s)
					}
				}
				return false
			}

			switch in.Kind {
			case KindTurnEnd, KindInterrupt:
				reason := ""
				if in.Kind == KindInterrupt {
					reason = "interrupted"
				}
				if turnID == "" {
					turnID = st.Current
				}
				if turnID == "" {
					if in.Kind == KindTurnEnd {
						u := &usage{}
						for _, req := range in.Requests {
							u.add(req, s)
						}
						ends = append(ends, turnEnd(a, s, in, reason, u))
					}
					return false
				}
				t := st.turn(turnID)
				for _, req := range in.Requests {
					t.Usage.add(req, s)
				}
				switch {
				case !t.Closed:
					ends = append(ends, turnEnd(a, s, in, reason, st.close(turnID)))
				case t.Usage.pending():
					// The turn went on after its end: only what is new.
					if reason == "" {
						reason = "continued"
					}
					ends = append(ends, turnEnd(a, s, in, reason, t.Usage.take()))
				}
				st.Current = ""
			case KindPrompt, KindToolUse, KindCompact, KindActivity, KindModelRequest:
				if turnID == "" && in.Kind == KindModelRequest {
					// A request that names no turn belongs to the open one.
					if t := st.Turns[st.Current]; t != nil && !t.Closed {
						turnID = st.Current
					} else {
						uncounted = len(in.Requests) > 0
					}
				}
				if turnID == "" {
					return false
				}
				t := st.turn(turnID)
				for _, req := range in.Requests {
					t.Usage.add(req, s)
				}
				if t.Closed {
					// An interruption may come without a turn id.
					if len(in.Requests) > 0 && st.Current == "" {
						st.Current = turnID
					}
					return false
				}
				st.Current = turnID
				// Anything that happens in the turn shows it did not die with its
				// last failed request.
				t.Fail = 0
				if in.Failed {
					st.Seq++
					t.Fail = st.Seq
					waiting = &confirm{in.Session, turnID, t.Fail}
				}
			}
			return false
		}
		err = updateState(a.Name(), in.Session, lockWait, func(st *session) bool {
			remove := apply(st)
			for _, t := range st.evicted {
				reason := "abandoned"
				if t.Closed {
					reason = "continued"
				}
				ends = append(ends, turnEnd(a, s, flush, reason, t.Usage.take()))
			}
			return remove
		})
	}
	if err != nil {
		// The state is unchanged: the counters stay for a later event.
		ends, agentUsage, continued, waiting, uncounted = nil, nil, false, nil, false
		s.logFailure("-", "state: "+cause(err))
	}
	if uncounted {
		s.logFailure("-", "request not counted: no turn id and no open turn")
	}

	events := ends
	for _, slug := range in.Slugs {
		m := metadata(a, s, in, slug)
		if in.Kind == KindAgentStop {
			addContext(m, in.CWD)
			agentUsage.addTo(m, s.noCost)
			if continued {
				m["reason"] = "continued"
			}
		}
		events = append(events, jobEvent{slug, m})
	}
	if len(events) > 0 {
		r.spawn(s, job{Agent: a.Name(), Events: events})
	}
	if waiting != nil {
		r.spawn(s, job{Agent: a.Name(), Events: []jobEvent{turnEnd(a, s, in, "failed", nil)}, Confirm: waiting})
	}
}

// flushSession takes what no later event of its own may send: the turns whose
// failure is not confirmed yet, the usage that arrived after the end of a turn
// or a subagent, and the usage of the turns that never ended. except is the turn
// that goes on: without it, only the end of the session tells a turn is over.
// Only that end does so for a subagent, which may outlive its turn.
func flushSession(a Adapter, s *settings, st *session, flush Input, except string, ending bool) []jobEvent {
	var out []jobEvent
	for _, id := range st.turnIDs() {
		t := st.Turns[id]
		switch {
		case id == except:
		case !t.Closed && t.Fail != 0:
			out = append(out, turnEnd(a, s, flush, "failed", st.close(id)))
		case t.Closed && t.Usage.pending():
			out = append(out, turnEnd(a, s, flush, "continued", t.Usage.take()))
		case !t.Closed && t.Usage.pending() && (ending || except != ""):
			out = append(out, turnEnd(a, s, flush, "abandoned", st.close(id)))
		}
	}
	for _, id := range st.agentIDs() {
		g := st.Agents[id]
		if !g.Usage.pending() || !g.Closed && !ending {
			continue
		}
		reason := "continued"
		if !g.Closed {
			reason = "abandoned"
			g.Closed, g.Event, g.Slugs = true, flush.Event, []string{a.AgentStopSlug()}
		}
		in := flush
		in.Event, in.Agent, in.AgentType, in.Reason, in.Tool = g.Event, id, g.Type, reason, ""
		u := g.Usage.take()
		for _, slug := range g.Slugs {
			m := metadata(a, s, in, slug)
			addContext(m, in.CWD)
			u.addTo(m, s.noCost)
			out = append(out, jobEvent{slug, m})
		}
	}
	return out
}

func (r *Runner) spawn(s *settings, j job) {
	data, err := json.Marshal(j)
	if err == nil && len(data) > maxHandover && len(j.Events) > 1 {
		first, rest := j, j
		first.Events, rest.Events = j.Events[:len(j.Events)/2], j.Events[len(j.Events)/2:]
		r.spawn(s, first)
		r.spawn(s, rest)
		return
	}
	if err == nil && r.Spawn != nil {
		err = r.Spawn(data)
	}
	if err != nil {
		s.logFailure("-", "detach: "+err.Error())
	}
}

// homeless removes the home directory from a message that may name a file.
func homeless(msg string) string {
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		return strings.ReplaceAll(msg, home+string(filepath.Separator), "~/")
	}
	return msg
}
