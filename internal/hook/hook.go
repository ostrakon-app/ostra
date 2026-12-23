package hook

import (
	"encoding/json"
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
	a, ok := adapters[agent]
	if !ok || stdin == nil {
		return
	}
	payload, err := io.ReadAll(io.LimitReader(stdin, maxPayload))
	if err != nil {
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
	if in.Kind == KindSessionStart {
		prune(time.Now())
	}

	if s.ready() {
		r.emit(a, s, in)
	}

	message := ""
	if in.Kind == KindSessionStart {
		message = r.check(a, s, in.Session)
	}
	if reply := a.Reply(event, message); reply != nil {
		_, _ = stdout.Write(reply)
	}
}

// turnEnd builds the turn end event of an input.
func turnEnd(a Adapter, s *settings, in Input, reason string, u *usage) jobEvent {
	in.Reason, in.Tool, in.Program, in.File = reason, "", "", ""
	slug := a.TurnEndSlug()
	m := metadata(a, s, in, slug)
	addContext(m, in.CWD)
	u.addTo(m, s.noCost)
	return jobEvent{slug, m}
}

func (r *Runner) emit(a Adapter, s *settings, in Input) {
	// A turn that failed is flushed by a later event, under that event's name.
	flush := in
	flush.Event, flush.Agent, flush.AgentType, flush.SessionSource = "PostModelRequest", "", "", ""

	var ends []jobEvent
	var agentUsage *usage
	var waiting *confirm

	err := updateState(a.Name(), in.Session, func(st *session) bool {
		main := in.Agent == ""
		turnID := cut(in.Turn, 128)
		switch in.Kind {
		case KindSessionStart:
			return false
		case KindPrompt, KindSessionEnd:
			except := ""
			if in.Kind == KindPrompt {
				except = turnID
			}
			for _, id := range st.failedTurns(except) {
				ends = append(ends, turnEnd(a, s, flush, "failed", st.close(id)))
			}
			if in.Kind == KindSessionEnd {
				return st.end()
			}
		case KindAgentStop:
			agentUsage = st.Agents[cut(in.Agent, 128)]
			delete(st.Agents, cut(in.Agent, 128))
		}

		if !main {
			if len(in.Requests) > 0 && in.Kind == KindModelRequest {
				id := cut(in.Agent, 128)
				if st.Agents == nil {
					st.Agents = map[string]*usage{}
				}
				if st.Agents[id] == nil {
					st.Agents[id] = &usage{}
				}
				for _, req := range in.Requests {
					st.Agents[id].add(req, s.prices)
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
						u.add(req, s.prices)
					}
					ends = append(ends, turnEnd(a, s, in, reason, u))
				}
				return false
			}
			if t := st.Turns[turnID]; t != nil && t.Closed {
				return false
			}
			u := st.close(turnID)
			for _, req := range in.Requests {
				u.add(req, s.prices)
			}
			ends = append(ends, turnEnd(a, s, in, reason, u))
			st.Current = ""
		case KindPrompt, KindToolUse, KindCompact, KindActivity, KindModelRequest:
			if turnID == "" {
				return false
			}
			t := st.turn(turnID)
			if t.Closed {
				return false
			}
			st.Current = turnID
			for _, req := range in.Requests {
				t.Usage.add(req, s.prices)
			}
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
	})
	if err != nil {
		s.logFailure("-", "state: "+cause(err))
	}

	events := ends
	for _, slug := range in.Slugs {
		m := metadata(a, s, in, slug)
		if in.Kind == KindAgentStop {
			addContext(m, in.CWD)
			if agentUsage == nil {
				agentUsage = &usage{}
			}
			for _, req := range in.Requests {
				agentUsage.add(req, s.prices)
			}
			agentUsage.addTo(m, s.noCost)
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

func (r *Runner) spawn(s *settings, j job) {
	data, err := json.Marshal(j)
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
