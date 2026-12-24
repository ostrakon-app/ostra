package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ostrakon-app/ostra/internal/faillog"
)

// The usage of a turn is accumulated across hook processes in one file per
// session. It holds counters, model names, ids and subagent types, nothing else.

const (
	staleState = 24 * time.Hour
	maxTurns   = 64
	maxSeen    = 2000
)

// cacheDir is $XDG_CACHE_HOME/ostra/hook, ~/.cache/ostra/hook by default. It is
// apart from the ~/.cache/ostrakon of the shell plugins.
func cacheDir() string {
	dir := os.Getenv("XDG_CACHE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".cache")
	}
	return filepath.Join(dir, "ostra", "hook")
}

var safeNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// safeName makes an id usable in a file name.
func safeName(id string) string {
	if safeNameRe.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

// writeFile replaces path atomically with a 0600 file.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	return os.Rename(tmp.Name(), path)
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

type tokens struct {
	In     int64 `json:"in"`
	Cached int64 `json:"cached"`
	Write  int64 `json:"write"`
	Out    int64 `json:"out"`
}

// usage is the sum of the requests of one turn or one subagent.
type usage struct {
	Models   map[string]*tokens `json:"models,omitempty"`
	Cost     float64            `json:"cost,omitempty"`
	Unpriced bool               `json:"unpriced,omitempty"` // a request had no known cost
	Seen     []string           `json:"seen,omitempty"`     // request id and attempt
}

func (u *usage) add(r Request, s *settings) {
	if r.ID != "" {
		key := fmt.Sprintf("%s/%d", cut(r.ID, 128), r.Attempt)
		if slices.Contains(u.Seen, key) {
			return
		}
		if len(u.Seen) < maxSeen {
			u.Seen = append(u.Seen, key)
		}
	}
	if r.NoUsage {
		u.Unpriced = true
		return
	}
	if u.Models == nil {
		u.Models = map[string]*tokens{}
	}
	model := cut(r.Model, 100)
	t := u.Models[model]
	if t == nil {
		t = &tokens{}
		u.Models[model] = t
	}
	in, cached, write, out := r.tokens()
	t.In, t.Cached, t.Write, t.Out = t.In+in, t.Cached+cached, t.Write+write, t.Out+out
	if cost, ok := s.prices.cost(r, s.long); ok {
		u.Cost += cost
	} else {
		u.Unpriced = true
	}
}

// addTo writes the counters into the metadata of an event. model is the one
// with the most output.
func (u *usage) addTo(m map[string]any, noCost bool) {
	if u == nil || len(u.Models) == 0 {
		return
	}
	models := make([]string, 0, len(u.Models))
	for name := range u.Models {
		models = append(models, name)
	}
	sort.Strings(models)
	var sum tokens
	top := models[0]
	for _, name := range models {
		t := u.Models[name]
		sum.In, sum.Cached, sum.Write, sum.Out = sum.In+t.In, sum.Cached+t.Cached, sum.Write+t.Write, sum.Out+t.Out
		if t.Out > u.Models[top].Out {
			top = name
		}
	}
	if top != "" {
		m["model"] = top
	}
	m["tok_in"], m["tok_out"], m["tok_cache_read"], m["tok_cache_write"] = sum.In, sum.Out, sum.Cached, sum.Write
	if !u.Unpriced && !noCost {
		m["cost_usd"] = round6(u.Cost)
	}
}

// pending reports whether there are counted tokens that were not sent.
func (u *usage) pending() bool { return len(u.Models) > 0 }

// take returns the counters to send and empties them. The request ids stay: a
// request is counted once, whatever was sent in between.
func (u *usage) take() *usage {
	out := *u
	*u = usage{Seen: out.Seen}
	return &out
}

type turn struct {
	// Usage is what was not sent yet.
	Usage usage `json:"usage"`
	// Closed: a turn end was sent. Another one is sent only for later usage.
	Closed bool `json:"closed,omitempty"`
	// Fail numbers the failed request that would end the turn unless something
	// else happens in it, 0 when there is none.
	Fail int `json:"fail,omitempty"`
	Seq  int `json:"seq"`
	// Last is the time of the newest event counted in the open turn.
	Last int64 `json:"last,omitempty"`
}

// subagent is the usage of one subagent, and what its end was sent with: the
// leftover of a subagent that went on goes out the same way.
type subagent struct {
	Usage  usage    `json:"usage"`
	Closed bool     `json:"closed,omitempty"`
	Event  string   `json:"event,omitempty"`
	Type   string   `json:"type,omitempty"`
	Slugs  []string `json:"slugs,omitempty"`
	Seq    int      `json:"seq"`
}

// flushed is what a prompt or a session end flushed with: its time, the turn
// that went on, and whether the session ended.
type flushed struct {
	At   int64  `json:"at"`
	Turn string `json:"turn,omitempty"`
	End  bool   `json:"end,omitempty"`
}

type session struct {
	Turns   map[string]*turn     `json:"turns,omitempty"`
	Agents  map[string]*subagent `json:"agents,omitempty"`
	Current string               `json:"current,omitempty"` // turn of the main thread
	Seq     int                  `json:"seq,omitempty"`
	// Flushed is the last prompt or session end counted.
	Flushed *flushed `json:"flushed,omitempty"`
	// Applied names the spooled events counted last.
	Applied []string `json:"applied,omitempty"`
	// evicted holds the turns dropped with unsent usage, for the caller to send.
	evicted []*turn
}

func statePath(agent, sid string) string {
	return filepath.Join(cacheDir(), "state", agent+"-"+safeName(sid)+".json")
}

func (s *session) turn(id string) *turn {
	if s.Turns == nil {
		s.Turns = map[string]*turn{}
	}
	t := s.Turns[id]
	if t == nil {
		s.Seq++
		t = &turn{Seq: s.Seq}
		s.Turns[id] = t
	}
	// Over maxTurns, a turn with nothing left to send goes first, then the oldest.
	for len(s.Turns) > maxTurns {
		oldest := ""
		var out *turn
		for k, v := range s.Turns {
			if k == id {
				continue
			}
			first := out == nil || v.Seq < out.Seq
			if out != nil && v.Usage.pending() != out.Usage.pending() {
				first = out.Usage.pending()
			}
			if first {
				oldest, out = k, v
			}
		}
		if out.Usage.pending() {
			s.evicted = append(s.evicted, out)
		}
		delete(s.Turns, oldest)
	}
	return t
}

// agent returns the entry of a subagent. Over maxTurns, the oldest ended ones
// with nothing left to send are forgotten.
func (s *session) agent(id string) *subagent {
	if s.Agents == nil {
		s.Agents = map[string]*subagent{}
	}
	g := s.Agents[id]
	if g == nil {
		s.Seq++
		g = &subagent{Seq: s.Seq}
		s.Agents[id] = g
	}
	for len(s.Agents) > maxTurns {
		oldest := ""
		for k, v := range s.Agents {
			if k != id && v.Closed && !v.Usage.pending() && (oldest == "" || v.Seq < s.Agents[oldest].Seq) {
				oldest = k
			}
		}
		if oldest == "" {
			break
		}
		delete(s.Agents, oldest)
	}
	return g
}

// close ends a turn and returns its usage. The id stays to refuse a second end.
func (s *session) close(id string) *usage {
	t := s.turn(id)
	t.Closed, t.Fail = true, 0
	return t.Usage.take()
}

// turnIDs lists the turns, oldest first.
func (s *session) turnIDs() []string {
	ids := make([]string, 0, len(s.Turns))
	for id := range s.Turns {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return s.Turns[ids[i]].Seq < s.Turns[ids[j]].Seq })
	return ids
}

// agentIDs lists the subagents, oldest first.
func (s *session) agentIDs() []string {
	ids := make([]string, 0, len(s.Agents))
	for id := range s.Agents {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return s.Agents[ids[i]].Seq < s.Agents[ids[j]].Seq })
	return ids
}

// updateState runs fn on the session state under the state lock, waited for at
// most wait. A missing or broken file is an empty state. then runs once the
// state is saved, still under the lock. On an error nothing changed: whatever fn
// took must not be sent.
func updateState(agent, sid string, wait time.Duration, fn func(*session), then ...func()) (err error) {
	path := statePath(agent, sid)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// One lock for every session, never removed: a lock file that is deleted
	// while a process waits on it no longer excludes anyone.
	unlock, err := faillog.LockWithin(filepath.Join(dir, ".lock"), wait)
	if err != nil {
		return err
	}
	defer unlock()
	defer func() {
		if err == nil {
			for _, f := range then {
				f()
			}
		}
	}()

	s := &session{}
	before, err := os.ReadFile(path)
	if err == nil && json.Unmarshal(before, s) != nil {
		s = &session{}
	}
	fn(s)
	after, err := json.Marshal(s)
	if err != nil || string(after) == string(before) || (before == nil && string(after) == "{}") {
		return err
	}
	return writeFile(path, after)
}

// prune removes the state, the spooled events and the once-per-session markers
// of old sessions. It returns how many events were never counted.
func prune(now time.Time) (lost int) {
	for _, sub := range []string{"state", "spool", "warned"} {
		dir := filepath.Join(cacheDir(), sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.Name() == ".lock" {
				continue
			}
			if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > staleState {
				if os.Remove(filepath.Join(dir, e.Name())) == nil && sub == "spool" && strings.HasSuffix(e.Name(), ".json") {
					lost++
				}
			}
		}
	}
	return lost
}

// end drops what did not end in a finished session: nothing of it is left to
// send. The ids of the turns and subagents already ended stay until the file is
// pruned, so that a late event cannot end one or count a request twice.
func (s *session) end() {
	for id, t := range s.Turns {
		if !t.Closed {
			delete(s.Turns, id)
		}
	}
	for id, g := range s.Agents {
		if !g.Closed {
			delete(s.Agents, id)
		}
	}
	s.Current = ""
}
