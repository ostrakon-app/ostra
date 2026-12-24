package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostrakon-app/ostra/internal/faillog"
)

// An event is written to the spool before the state lock is waited for, and
// whoever holds the lock next counts every spooled event of the session, oldest
// first: a busy lock delays an event, it does not lose it. When no hook gets the
// lock, a detached process waits for it. An event that cannot be counted for
// another reason stays spooled for a later one.

// spooling is false where there is no file lock: it is never busy there, and two
// hooks reading the spool would both count it.
const spooling = runtime.GOOS != "windows"

// record is one event as the counters need it: ids, token counts and metadata
// already reduced by the privacy settings.
type record struct {
	At        int64     `json:"at"` // when the hook started, Unix nanoseconds
	Session   string    `json:"session"`
	Kind      Kind      `json:"kind"`
	Turn      string    `json:"turn,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	AgentType string    `json:"agent_type,omitempty"`
	Event     string    `json:"event,omitempty"`
	Requests  []Request `json:"requests,omitempty"`
	Failed    bool      `json:"failed,omitempty"`
	// End is the metadata of a turn end of this event, Flush of what it sends
	// for earlier ones, Stops the events of a subagent end.
	End   map[string]any `json:"end,omitempty"`
	Flush map[string]any `json:"flush"`
	Stops []jobEvent     `json:"stops,omitempty"`

	file string // "" when not spooled
}

func newRecord(a Adapter, s *settings, in Input, at time.Time) *record {
	rec := &record{At: at.UnixNano(), Session: in.Session, Kind: in.Kind, Turn: cut(in.Turn, 128),
		Agent: cut(in.Agent, 128), AgentType: cut(in.AgentType, 100), Event: cut(in.Event, 100), Failed: in.Failed}
	for _, req := range in.Requests {
		req.ID, req.Model = cut(req.ID, 128), cut(req.Model, 100)
		rec.Requests = append(rec.Requests, req)
	}

	// A turn that failed or went on is flushed by a later event, under the name
	// of a model request.
	flush := in
	flush.Event, flush.Agent, flush.AgentType, flush.SessionSource, flush.Label = a.RequestEvent(), "", "", "", ""
	flush.Reason, flush.Tool, flush.Program, flush.File, flush.Skill = "", "", "", "", ""
	rec.Flush = metadata(a, s, flush, a.TurnEndSlug())
	addContext(rec.Flush, in.CWD)

	if in.Kind == KindTurnEnd || in.Kind == KindInterrupt || in.Failed {
		end := in
		end.Reason, end.Tool, end.Program, end.File, end.Skill = "", "", "", "", ""
		rec.End = metadata(a, s, end, a.TurnEndSlug())
		addContext(rec.End, in.CWD)
	}
	if in.Kind == KindAgentStop {
		for _, slug := range in.Slugs {
			m := metadata(a, s, in, slug)
			addContext(m, in.CWD)
			rec.Stops = append(rec.Stops, jobEvent{slug, m})
		}
	}
	return rec
}

// turnEnd completes a turn end event from the metadata of a record.
func turnEnd(a Adapter, s *settings, meta map[string]any, reason string, u *usage) jobEvent {
	m := maps.Clone(meta)
	if reason != "" {
		m["reason"] = reason
	}
	u.addTo(m, s.noCost)
	return jobEvent{a.TurnEndSlug(), m}
}

func spoolDir() string { return filepath.Join(cacheDir(), "spool") }

func spoolPrefix(agent, sid string) string { return agent + "-" + safeName(sid) + "~" }

// write spools the record. The name sorts the events of a session by time.
func (rec *record) write(agent string) error {
	path := filepath.Join(spoolDir(), fmt.Sprintf("%s%020d-%s.json", spoolPrefix(agent, rec.Session), rec.At, uuid.NewString()))
	if err := writeJSON(path, rec); err != nil {
		return err
	}
	rec.file = path
	return nil
}

func (rec *record) remove() {
	if rec.file != "" {
		_ = os.Remove(rec.file)
	}
}

// spooled lists the record files whose name starts with prefix, oldest first
// within a session.
func spooled(prefix string) []string {
	entries, err := os.ReadDir(spoolDir())
	if err != nil {
		return nil
	}
	var paths []string
	for _, e := range entries { // sorted by name
		if name := e.Name(); strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".json") {
			paths = append(paths, filepath.Join(spoolDir(), name))
		}
	}
	return paths
}

// readRecord drops a record that cannot be counted any more, and says so.
func readRecord(s *settings, path string) *record {
	rec := &record{}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil || json.Unmarshal(data, rec) != nil || rec.Flush == nil:
		s.logFailure("-", "state: unreadable event not counted")
	case time.Since(time.Unix(0, rec.At)) > staleState:
		s.logFailure("-", "state: event older than a day not counted")
	default:
		rec.file = path
		return rec
	}
	_ = os.Remove(path)
	return nil
}

// outcome is what counting events leaves to send.
type outcome struct {
	events    []jobEvent
	confirms  []job
	uncounted bool
}

// count counts the spooled events of a session, plus own when it could not be
// spooled, under the state lock waited for at most wait. On an error nothing
// changed and out is untouched.
func count(a Adapter, s *settings, sid string, wait time.Duration, own *record, out *outcome) error {
	var recs []*record
	var got outcome
	err := updateState(a.Name(), sid, wait, func(st *session) {
		if spooling {
			for _, path := range spooled(spoolPrefix(a.Name(), sid)) {
				if rec := readRecord(s, path); rec != nil {
					recs = append(recs, rec)
				}
			}
		}
		if own != nil && own.file == "" {
			recs = append(recs, own)
		}
		if len(recs) == 0 {
			return
		}
		// The names are saved with the counters: a process that dies before it
		// removes the files leaves records that are not counted again.
		counted := st.Applied
		st.Applied = nil
		for _, rec := range recs {
			if rec.file != "" {
				name := filepath.Base(rec.file)
				st.Applied = append(st.Applied, name)
				if slices.Contains(counted, name) {
					continue
				}
			}
			apply(a, s, st, rec, &got)
			for _, t := range st.evicted {
				reason := "abandoned"
				if t.Closed {
					reason = "continued"
				}
				got.events = append(got.events, turnEnd(a, s, rec.Flush, reason, t.Usage.take()))
			}
			st.evicted = nil
		}
	}, func() {
		// Under the lock, so that no other hook counts them again.
		for _, rec := range recs {
			rec.remove()
		}
	})
	if err != nil {
		return err
	}
	out.events = append(out.events, got.events...)
	out.confirms = append(out.confirms, got.confirms...)
	out.uncounted = out.uncounted || got.uncounted
	return nil
}

// apply counts one event in the session state. One that is older than the last
// prompt or session end was counted too late for it: what it leaves is sent the
// way that flush would have sent it.
func apply(a Adapter, s *settings, st *session, rec *record, out *outcome) {
	f := st.Flushed
	if f == nil || rec.At >= f.At {
		applyEvent(a, s, st, rec, out)
		return
	}
	current := st.Current
	applyEvent(a, s, st, rec, out)
	out.events = append(out.events, flushSession(a, s, st, rec.Flush, f.Turn, f.End)...)
	st.Current = current
}

func applyEvent(a Adapter, s *settings, st *session, rec *record, out *outcome) {
	main := rec.Agent == ""
	turnID := rec.Turn
	switch rec.Kind {
	case KindPrompt, KindSessionEnd:
		except := ""
		if rec.Kind == KindPrompt {
			except = turnID
		}
		ending := rec.Kind == KindSessionEnd
		out.events = append(out.events, flushSession(a, s, st, rec.Flush, except, ending)...)
		if st.Flushed == nil || rec.At >= st.Flushed.At {
			st.Flushed = &flushed{At: rec.At, Turn: except, End: ending}
		}
		if ending {
			st.end()
			return
		}
	case KindAgentStop:
		g := st.agent(rec.Agent)
		for _, req := range rec.Requests {
			g.Usage.add(req, s)
		}
		continued := rec.Agent != "" && g.Closed && g.Usage.pending()
		g.Closed, g.Event, g.Type = true, rec.Event, rec.AgentType
		g.Slugs = nil
		u := g.Usage.take()
		for _, e := range rec.Stops {
			g.Slugs = append(g.Slugs, e.Slug)
			e.Meta = maps.Clone(e.Meta)
			u.addTo(e.Meta, s.noCost)
			if continued {
				e.Meta["reason"] = "continued"
			}
			out.events = append(out.events, e)
		}
	}

	if !main {
		if rec.Kind == KindAgentStart && rec.AgentType != "" {
			// A subagent that never stops is sent with its type.
			st.agent(rec.Agent).Type = rec.AgentType
		}
		if len(rec.Requests) > 0 && rec.Kind == KindModelRequest {
			g := st.agent(rec.Agent)
			for _, req := range rec.Requests {
				g.Usage.add(req, s)
			}
		}
		return
	}

	switch rec.Kind {
	case KindTurnEnd, KindInterrupt:
		reason := ""
		if rec.Kind == KindInterrupt {
			reason = "interrupted"
		}
		if turnID == "" {
			turnID = st.Current
		}
		if turnID == "" {
			if rec.Kind == KindTurnEnd {
				u := &usage{}
				for _, req := range rec.Requests {
					u.add(req, s)
				}
				out.events = append(out.events, turnEnd(a, s, rec.End, reason, u))
			}
			return
		}
		t := st.turn(turnID)
		for _, req := range rec.Requests {
			t.Usage.add(req, s)
		}
		switch {
		case !t.Closed:
			out.events = append(out.events, turnEnd(a, s, rec.End, reason, st.close(turnID)))
		case t.Usage.pending():
			// The turn went on after its end: only what is new.
			if reason == "" {
				reason = "continued"
			}
			out.events = append(out.events, turnEnd(a, s, rec.End, reason, t.Usage.take()))
		}
		st.Current = ""
	case KindPrompt, KindToolUse, KindCompact, KindActivity, KindModelRequest:
		if turnID == "" && rec.Kind == KindModelRequest {
			// A request that names no turn belongs to the open one.
			if t := st.Turns[st.Current]; t != nil && !t.Closed {
				turnID = st.Current
			} else {
				out.uncounted = out.uncounted || len(rec.Requests) > 0
			}
		}
		if turnID == "" {
			return
		}
		t := st.turn(turnID)
		for _, req := range rec.Requests {
			t.Usage.add(req, s)
		}
		if t.Closed {
			// An interruption may come without a turn id.
			if len(rec.Requests) > 0 && st.Current == "" {
				st.Current = turnID
			}
			return
		}
		st.Current = turnID
		// An event counted after a newer one says nothing about the last failure.
		if rec.At < t.Last {
			return
		}
		// Anything that happens in the turn shows it did not die with its last
		// failed request.
		t.Last, t.Fail = rec.At, 0
		if rec.Failed {
			st.Seq++
			t.Fail = st.Seq
			out.confirms = append(out.confirms, job{Agent: a.Name(),
				Events:  []jobEvent{turnEnd(a, s, rec.End, "failed", nil)},
				Confirm: &confirm{Session: rec.Session, Turn: turnID, Fail: t.Fail, At: rec.At}})
		}
	}
}

// dispatch hands what was counted, plus more events, to delivery processes.
func (r *Runner) dispatch(a Adapter, s *settings, out outcome, more ...jobEvent) {
	if out.uncounted {
		s.logFailure("-", "request not counted: no turn id and no open turn")
	}
	if events := append(out.events, more...); len(events) > 0 {
		r.spawn(s, job{Agent: a.Name(), Events: events})
	}
	for _, j := range out.confirms {
		r.spawn(s, j)
	}
}

// drain waits for the state lock in place of the hooks that did not get it, and
// counts what they spooled. One drainer runs per agent and the others leave at
// once, so that processes do not pile up, and it gives up after DrainWait, or
// when a pass leaves the spool as it found it.
func (r *Runner) drain(a Adapter, s *settings) {
	wait := r.DrainWait
	if wait == 0 {
		wait = drainWait
	}
	deadline := time.Now().Add(wait)
	prefix := a.Name() + "-"
	for {
		unlock, ok, err := faillog.TryLock(filepath.Join(spoolDir(), ".lock"))
		if err != nil || !ok {
			return
		}
		done := map[string]bool{}
		paths := spooled(prefix)
		for _, path := range paths {
			rec := readRecord(s, path)
			if rec == nil || done[rec.Session] {
				continue
			}
			done[rec.Session] = true
			var out outcome
			if err = count(a, s, rec.Session, time.Until(deadline), nil, &out); err != nil {
				break
			}
			// Sent at once: what the state gave away is not held while the next
			// session is counted.
			r.dispatch(a, s, out)
		}
		unlock()
		// A hook that spooled while the drain lock was held started no drainer
		// of its own: look again now that it is released.
		left := spooled(prefix)
		if len(left) == 0 {
			return
		}
		if err != nil || !time.Now().Before(deadline) {
			reason := "out of time"
			if err != nil {
				reason = cause(err)
			}
			s.logFailure("-", fmt.Sprintf("state: %s, %d events not counted yet", reason, len(left)))
			return
		}
		// No progress: the next pass would find the same files.
		if slices.Equal(paths, left) {
			s.logFailure("-", fmt.Sprintf("state: %d spooled events cannot be removed", len(left)))
			return
		}
	}
}
