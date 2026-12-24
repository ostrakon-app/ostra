package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/faillog"
)

const (
	cacheTTL        = 24 * time.Hour
	resolveThrottle = 60 * time.Second
	resolveWait     = 30 * time.Second
	requestTimeout  = 5 * time.Second
	connectTimeout  = 3 * time.Second
	maxPages        = 100
	maxJob          = 1 << 20
)

func (s *settings) logFailure(trigger, msg string) {
	if s.logWait > 0 {
		_ = faillog.AppendWithin(s.failLog, s.failMax, trigger, homeless(msg), s.logWait)
		return
	}
	_ = faillog.Append(s.failLog, s.failMax, trigger, homeless(msg))
}

// newClient authenticates with the hook key only: no login session, and no
// redirect that would take the key elsewhere.
func (s *settings) newClient(userAgent string, timeout, connect time.Duration) *client.Client {
	return client.New(s.endpoint, client.NewAuthResolver(s.key, "", nil)).
		WithUserAgent(userAgent).
		WithTimeouts(timeout, connect).
		WithoutRedirects()
}

// requestError is a transport error without the URL, which may hold userinfo.
func requestError(err error) string {
	if errors.Is(err, client.ErrTimeout) {
		return client.ErrTimeout.Error()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return "request failed: " + ue.Err.Error()
	}
	return "request failed"
}

// transportError is requestError as an error that keeps the timeout recognisable.
func transportError(err error) error {
	var local *client.LocalError
	if errors.As(err, &local) {
		return local
	}
	if errors.Is(err, client.ErrTimeout) {
		return client.ErrTimeout
	}
	return errors.New(requestError(err))
}

// statusError is an answer the server gave that is not the expected one.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d", int(e)) }

// store is the local files of one agent on one API.
type store struct{ prefix string }

func newStore(agent, endpoint string) store {
	sum := sha256.Sum256([]byte(endpoint))
	return store{filepath.Join(cacheDir(), agent+"-"+hex.EncodeToString(sum[:8]))}
}

func (st store) cacheFile() string { return st.prefix + "-triggers.json" }
func (st store) lockFile() string  { return st.prefix + "-resolve.lock" }
func (st store) stampFile() string { return st.prefix + "-resolve.stamp" }
func (st store) failFile() string  { return st.prefix + "-fail.json" }

// createFile exists while a creation was last refused for a missing scope. It is
// apart from failFile, which a successful send removes.
func (st store) createFile() string { return st.prefix + "-create-refused" }

type triggerCache struct {
	FetchedAt int64             `json:"fetched_at"`
	Triggers  map[string]string `json:"triggers"`
}

func (st store) read() triggerCache {
	var c triggerCache
	if data, err := os.ReadFile(st.cacheFile()); err == nil && json.Unmarshal(data, &c) != nil {
		c = triggerCache{}
	}
	for slug, id := range c.Triggers {
		if uuid.Validate(id) != nil {
			delete(c.Triggers, slug)
		}
	}
	return c
}

func (c triggerCache) stale() bool { return time.Since(time.Unix(c.FetchedAt, 0)) > cacheTTL }

func (c triggerCache) complete(slugs []string) bool {
	for _, slug := range slugs {
		if c.Triggers[slug] == "" {
			return false
		}
	}
	return true
}

func (c triggerCache) completeAndFresh(slugs []string) bool {
	return c.complete(slugs) && !c.stale()
}

// failure is the last send the server refused for a configuration reason, kept
// for the next SessionStart.
type failure struct {
	Code int `json:"code"`
	// Reason is one of the refused constants, else empty: no text of the server
	// is kept.
	Reason  string `json:"reason,omitempty"`
	Trigger string `json:"trigger,omitempty"`
}

// The reasons of a 403 on a send.
const (
	refusedScope = "scope" // the key lacks trigger:hit
	refusedOwner = "owner" // the trigger is another account's
)

// refusedReason tells the two apart: the server gives both the same error code.
func refusedReason(res *client.Response) string {
	var body struct {
		Message string `json:"message"`
	}
	if res.StatusCode != http.StatusForbidden || json.Unmarshal(res.Body, &body) != nil {
		return ""
	}
	switch {
	case body.Message == "trigger does not belong to your account":
		return refusedOwner
	case strings.HasPrefix(body.Message, "insufficient permissions (required scope: trigger:hit:"):
		return refusedScope
	}
	return ""
}

// sent forgets the last refusal once an event goes through. The refusal of one
// trigger of another account stays: the other triggers say nothing about it.
func (st store) sent(id string) {
	var f failure
	if data, err := os.ReadFile(st.failFile()); err == nil && json.Unmarshal(data, &f) == nil &&
		f.Reason == refusedOwner && f.Trigger != id {
		return
	}
	_ = os.Remove(st.failFile())
}

type delivery struct {
	adapter Adapter
	s       *settings
	client  *client.Client
	store   store
}

// Deliver sends the events of a job. It runs in the detached process.
func (r *Runner) Deliver(stdin io.Reader) {
	data, err := io.ReadAll(io.LimitReader(stdin, maxJob))
	if err != nil {
		return
	}
	var j job
	if json.Unmarshal(data, &j) != nil {
		return
	}
	a, ok := adapters[j.Agent]
	if !ok {
		return
	}
	if j.Confirm != nil {
		r.waitGrace(j.Confirm.At)
	}
	// Read after the grace period, and before anything is taken from the state:
	// a setup that cannot send leaves the counters for a later event.
	s := loadSettings(a)
	if !s.ready() {
		return
	}
	if j.Drain {
		r.drain(a, s)
		return
	}
	if j.Confirm != nil && !r.confirmFailure(a, s, &j) {
		return
	}
	d := &delivery{adapter: a, s: s, store: newStore(a.Name(), s.endpoint),
		client: s.newClient(r.UserAgent, requestTimeout, connectTimeout)}
	stale := false
	for _, e := range j.Events {
		stale = d.send(e) || stale
	}
	if stale {
		d.resolve()
	}
}

// waitGrace leaves a failed request the time to be retried, from when it failed.
func (r *Runner) waitGrace(at int64) {
	grace, sleep := r.FailGrace, r.Sleep
	if grace == 0 {
		grace = failGrace
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	if at > 0 {
		grace = min(grace, grace-time.Since(time.Unix(0, at)))
	}
	sleep(max(grace, 0))
}

// confirmFailure closes the turn if nothing else happened in it since its failed
// request, spooled events included, and completes the event with the turn's usage.
func (r *Runner) confirmFailure(a Adapter, s *settings, j *job) bool {
	deadline := time.Now().Add(resolveWait)
	var out outcome
	err := count(a, s, j.Confirm.Session, resolveWait, nil, &out)
	r.dispatch(a, s, out)
	var u *usage
	if err == nil {
		err = updateState(a.Name(), j.Confirm.Session, time.Until(deadline), func(st *session) {
			if t := st.Turns[j.Confirm.Turn]; t != nil && !t.Closed && t.Fail == j.Confirm.Fail {
				u = st.close(j.Confirm.Turn)
			}
		})
	}
	if err != nil {
		s.logFailure("-", "state: "+cause(err))
		return false
	}
	if u == nil || len(j.Events) != 1 {
		return false
	}
	u.addTo(j.Events[0].Meta, s.noCost)
	return true
}

// send posts one event and reports whether the trigger cache needs a refresh.
func (d *delivery) send(e jobEvent) (stale bool) {
	cache := d.store.read()
	id := cache.Triggers[e.Slug]
	if id == "" {
		d.resolve()
		cache = d.store.read()
		if id = cache.Triggers[e.Slug]; id == "" {
			d.s.logFailure(e.Slug, "event dropped: the trigger is not resolved")
			return false
		}
	}
	status := d.post(id, e)
	if status == http.StatusNotFound {
		// The trigger was deleted: forget it, find or create it again.
		d.purge(e.Slug, id)
		d.resolve()
		if next := d.store.read().Triggers[e.Slug]; next != "" {
			d.post(next, e)
		}
		return false
	}
	return cache.stale()
}

func (d *delivery) post(id string, e jobEvent) int {
	res, err := d.client.Post("/triggers/"+id+"/events", map[string]any{"metadata": e.Meta}, nil)
	if err != nil {
		d.s.logFailure(id, requestError(err))
		return 0
	}
	switch {
	case res.OK():
		d.store.sent(id)
	default:
		d.s.logFailure(id, fmt.Sprintf("HTTP %d", res.StatusCode))
		if code := res.StatusCode; (code >= 300 && code < 400) || code == 401 || code == 403 {
			_ = writeJSON(d.store.failFile(), failure{code, refusedReason(res), id})
		}
	}
	return res.StatusCode
}

// gone forgets the refusal of a trigger that was deleted: there is nothing left
// to warn about.
func (st store) gone(id string) {
	var f failure
	if data, err := os.ReadFile(st.failFile()); err == nil && json.Unmarshal(data, &f) == nil && f.Trigger == id {
		_ = os.Remove(st.failFile())
	}
}

// purge forgets a trigger id, unless another process already replaced it.
func (d *delivery) purge(slug, id string) {
	d.store.gone(id)
	unlock, ok := d.lock()
	if !ok {
		return
	}
	defer unlock()
	c := d.store.read()
	if c.Triggers[slug] != id {
		return
	}
	delete(c.Triggers, slug)
	_ = writeJSON(d.store.cacheFile(), c)
	_ = os.Remove(d.store.stampFile())
}

// lock takes the resolver lock, waiting for a running resolver: the event that
// found no cached id is sent once that one is done.
func (d *delivery) lock() (func(), bool) {
	if os.MkdirAll(cacheDir(), 0o700) != nil {
		return nil, false
	}
	deadline := time.Now().Add(resolveWait)
	for {
		unlock, ok, err := faillog.TryLock(d.store.lockFile())
		if err != nil {
			return nil, false
		}
		if ok {
			return unlock, true
		}
		if time.Now().After(deadline) {
			return nil, false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

type remoteTrigger struct {
	ID      string  `json:"id"`
	Slug    string  `json:"slug"`
	Name    string  `json:"name"`
	GroupID *string `json:"group_id"`
	// Shared: another owner's, shared with the account. Set by listTriggers.
	Shared bool `json:"-"`
}

type remoteGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listPage reads a list answer: an array, or an object with data and a cursor.
func listPage[T any](body []byte) (items []T, next string, err error) {
	if err := json.Unmarshal(body, &items); err == nil {
		return items, "", nil
	}
	var page struct {
		Data       *[]T            `json:"data"`
		Cursor     json.RawMessage `json:"cursor"`
		NextCursor string          `json:"next_cursor"`
		HasMore    *bool           `json:"has_more"`
	}
	if err := json.Unmarshal(body, &page); err != nil || page.Data == nil {
		return nil, "", errors.New("unexpected list answer")
	}
	more := page.HasMore
	next = page.NextCursor
	var object struct {
		Next    string `json:"next"`
		HasMore *bool  `json:"has_more"`
	}
	if json.Unmarshal(page.Cursor, &next) != nil && json.Unmarshal(page.Cursor, &object) == nil {
		next, more = object.Next, object.HasMore
	}
	if more != nil && !*more {
		next = ""
	}
	return *page.Data, next, nil
}

// listAll follows the cursor. Any failure returns an error: a partial list must
// never lead to a creation.
func listAll[T any](c *client.Client, path string, query ...map[string]string) ([]T, error) {
	var all []T
	cursor := ""
	for range maxPages {
		params := map[string]string{"cursor": cursor}
		for _, q := range query {
			maps.Copy(params, q)
		}
		res, err := c.Get(path, params, nil)
		if err != nil {
			return nil, transportError(err)
		}
		if !res.OK() {
			return nil, statusError(res.StatusCode)
		}
		items, next, err := listPage[T](res.Body)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == "" {
			return all, nil
		}
		cursor = next
	}
	return nil, errors.New("too many pages")
}

// pick finds a trigger by slug, then by exact name among the account's own: a
// name, unlike a slug, says nothing when the trigger is another owner's.
func pick(triggers []remoteTrigger, slug string) (remoteTrigger, bool) {
	for _, t := range triggers {
		if t.Slug == slug && uuid.Validate(t.ID) == nil {
			return t, true
		}
	}
	for _, t := range triggers {
		if t.Name == slug && !t.Shared && uuid.Validate(t.ID) == nil {
			return t, true
		}
	}
	return remoteTrigger{}, false
}

func (t remoteTrigger) ungrouped() bool { return t.GroupID == nil || *t.GroupID == "" }

// listFor lists the triggers to pick slugs from. Whose they are takes one more
// request, made only when one of them would be matched by its name or, when
// grouping, put in the group.
func listFor(c *client.Client, grouping bool, slugs ...string) ([]remoteTrigger, error) {
	all, err := listAll[remoteTrigger](c, "/triggers")
	if err != nil {
		return nil, err
	}
	for _, slug := range slugs {
		if t, ok := pick(all, slug); ok && (t.Slug != slug || grouping && t.ungrouped()) {
			return markShared(c, all)
		}
	}
	return all, nil
}

func createdID(res *client.Response) string {
	var body struct {
		ID   string `json:"id"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(res.Body, &body)
	for _, id := range []string{body.ID, body.Data.ID} {
		if uuid.Validate(id) == nil {
			return id
		}
	}
	return ""
}

// pickGroup finds a group by name, exact then case-insensitive.
func pickGroup(groups []remoteGroup, name string) string {
	for _, fold := range []bool{false, true} {
		for _, g := range groups {
			if (g.Name == name || fold && strings.EqualFold(g.Name, name)) && uuid.Validate(g.ID) == nil {
				return g.ID
			}
		}
	}
	return ""
}

// createGroup creates the group, or finds the one that was created meanwhile.
func createGroup(c *client.Client, name, icon, color string) (id string, created bool, err error) {
	res, err := c.Post("/groups", map[string]any{"name": name, "icon": icon, "color": color}, nil)
	if err != nil {
		return "", false, transportError(err)
	}
	switch {
	case res.OK():
		if id = createdID(res); id != "" {
			return id, true, nil
		}
		return "", false, errors.New("unexpected answer")
	case res.StatusCode == http.StatusConflict:
		groups, err := listAll[remoteGroup](c, "/groups")
		if err != nil {
			return "", false, err
		}
		if id = pickGroup(groups, name); id != "" {
			return id, false, nil
		}
	}
	return "", false, statusError(res.StatusCode)
}

// group finds the group or creates it. Best effort: "" when the key lacks the
// group scopes or anything fails.
func (d *delivery) group() string {
	groups, err := listAll[remoteGroup](d.client, "/groups")
	if err != nil {
		return ""
	}
	if id := pickGroup(groups, d.s.group); id != "" {
		return id
	}
	id, _, _ := createGroup(d.client, d.s.group, d.s.icon, d.s.color)
	return id
}

// create makes a trigger, in the group when there is one. It returns the id.
func (d *delivery) create(slug, gid string) string {
	body := map[string]any{"name": slug, "slug": slug}
	if gid != "" {
		body["group_id"] = gid
	}
	res, err := d.client.Post("/triggers", body, nil)
	if err != nil {
		d.s.logFailure(slug, "create: "+requestError(err))
		return ""
	}
	switch {
	case res.OK():
		_ = os.Remove(d.store.createFile())
		return createdID(res)
	case res.StatusCode == http.StatusConflict:
		if all, err := listFor(d.client, false, slug); err == nil {
			t, _ := pick(all, slug)
			return t.ID
		}
	case gid != "" && (res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusForbidden):
		return d.create(slug, "") // the group is refused: the trigger matters more
	default:
		d.s.logFailure(slug, fmt.Sprintf("create: HTTP %d", res.StatusCode))
		if res.StatusCode == http.StatusForbidden {
			_ = writeFile(d.store.createFile(), refusalMarker(res))
		}
	}
	return ""
}

// limitReached is the error code of the server for a creation the plan refuses:
// a 403 too, like a missing scope.
const limitReached = "limit_reached"

// refusalMarker is what the create-refused file holds: limitReached, else nothing.
func refusalMarker(res *client.Response) []byte {
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(res.Body, &body) == nil && body.Error == limitReached {
		return []byte(limitReached)
	}
	return nil
}

// resolve fills the trigger cache: one resolver at a time per API and agent, at
// most one attempt per resolveThrottle.
func (d *delivery) resolve() {
	unlock, ok := d.lock()
	if !ok {
		return
	}
	defer unlock()

	slugs := d.adapter.Slugs()
	if d.store.read().completeAndFresh(slugs) {
		return
	}
	if info, err := os.Stat(d.store.stampFile()); err == nil && time.Since(info.ModTime()) < resolveThrottle {
		return
	}
	if writeFile(d.store.stampFile(), nil) != nil {
		return
	}

	all, err := listFor(d.client, d.s.group != "", slugs...)
	if err != nil {
		d.s.logFailure("-", "resolve: list triggers: "+err.Error())
		return
	}

	// The group is looked up only when there is something to put in it, so a
	// user who moved every trigger elsewhere gets no empty group back.
	found := map[string]remoteTrigger{}
	needGroup := false
	for _, slug := range slugs {
		t, ok := pick(all, slug)
		if ok {
			found[slug] = t
		}
		needGroup = needGroup || !ok || t.ungrouped() && !t.Shared
	}
	gid := ""
	if needGroup && d.s.group != "" {
		gid = d.group()
	}

	cache := triggerCache{FetchedAt: time.Now().Unix(), Triggers: map[string]string{}}
	for _, slug := range slugs {
		t, ok := found[slug]
		switch {
		case !ok:
			t.ID = d.create(slug, gid)
		case gid != "" && t.ungrouped() && !t.Shared:
			// Best effort: a key without trigger:manage gets a 403.
			_, _ = d.client.Patch("/triggers/"+t.ID, map[string]any{"group_id": gid}, nil)
		}
		if t.ID != "" {
			cache.Triggers[slug] = t.ID
		}
	}
	if err := writeJSON(d.store.cacheFile(), cache); err != nil {
		d.s.logFailure("-", "resolve: cache write: "+cause(err))
	}
}
