package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ostrakon-app/ostra/internal/faillog"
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
	// drainWait bounds the life of the process that waits for the state lock in
	// place of the hooks.
	drainWait = 30 * time.Second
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
	LockWait  time.Duration
	DrainWait time.Duration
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
	// Drain: count the spooled events once the state lock is free.
	Drain bool `json:"drain,omitempty"`
}

type jobEvent struct {
	Slug string         `json:"slug"`
	Meta map[string]any `json:"meta"`
}

type confirm struct {
	Session string `json:"session"`
	Turn    string `json:"turn"`
	Fail    int    `json:"fail"`
	At      int64  `json:"at"` // of the failed request, Unix nanoseconds
}

// Handle processes one hook call. It does no network request, except the
// configuration check of SessionStart, and reports nothing to the caller.
func (r *Runner) Handle(agent, event string, stdin io.Reader, stdout io.Writer) {
	start := time.Now()
	deadline := start.Add(startBudget)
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
		if n := prune(time.Now()); n > 0 {
			s.logFailure("-", fmt.Sprintf("state: %d events older than a day not counted", n))
		}
	}

	if s.ready() {
		r.emit(a, s, in, start)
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

func (r *Runner) emit(a Adapter, s *settings, in Input, start time.Time) {
	var out outcome
	deferred := false
	if in.Kind == KindSessionStart {
		// Events a killed process left behind are counted now.
		deferred = spooling && len(spooled(a.Name()+"-")) > 0
	} else {
		rec := newRecord(a, s, in, start)
		if spooling {
			if err := rec.write(a.Name()); err != nil {
				s.logFailure("-", "state: spool: "+cause(err))
			}
		}
		wait := r.LockWait
		if wait == 0 {
			wait = lockWait
		}
		err := count(a, s, in.Session, wait, rec, &out)
		switch {
		case errors.Is(err, faillog.ErrLocked) && rec.file != "":
			deferred = true
		case err != nil:
			// The state is unchanged: the counters and a spooled record stay
			// for a later event.
			s.logFailure("-", "state: "+cause(err))
		}
		// A subagent end carries its usage: whoever counts it sends it.
		if in.Kind == KindAgentStop && (rec.file != "" || err == nil) {
			in.Slugs = nil
		}
	}

	var events []jobEvent
	for _, slug := range in.Slugs {
		m := metadata(a, s, in, slug)
		if in.Kind == KindAgentStop {
			addContext(m, in.CWD)
		}
		events = append(events, jobEvent{slug, m})
	}
	r.dispatch(a, s, out, events...)
	if deferred {
		r.spawn(s, job{Agent: a.Name(), Drain: true})
	}
}

// flushSession takes what no later event of its own may send: the turns whose
// failure is not confirmed yet, the usage that arrived after the end of a turn
// or a subagent, and the usage of the turns that never ended. except is the turn
// that goes on: without it, only the end of the session tells a turn is over.
// Only that end does so for a subagent, which may outlive its turn.
func flushSession(a Adapter, s *settings, st *session, flush map[string]any, except string, ending bool) []jobEvent {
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
			g.Closed, g.Event, g.Slugs = true, a.RequestEvent(), []string{a.AgentStopSlug()}
		}
		u := g.Usage.take()
		for _, slug := range g.Slugs {
			m := maps.Clone(flush)
			m["trigger"], m["tool"], m["reason"] = slug, g.Event, reason
			if g.Type != "" {
				m["agent_type"] = g.Type
			}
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
