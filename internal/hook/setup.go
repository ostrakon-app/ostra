package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/config"
)

// The statuses of the items of a setup report.
const (
	StatusFound       = "found"
	StatusCreated     = "created"
	StatusAttached    = "attached"
	StatusLeftAlone   = "left_alone"
	StatusKept        = "kept"
	StatusFailed      = "failed"
	StatusNone        = "none"
	StatusWritten     = "written"
	StatusUnchanged   = "unchanged"
	StatusWouldCreate = "would_create"
	StatusWouldAttach = "would_attach"
	StatusWouldWrite  = "would_write"
)

var keyScopes = []string{"trigger:read:*", "trigger:create:*", "trigger:hit:*"}

// SetupOptions is what `ostra hook setup` brings to the core.
type SetupOptions struct {
	Agent string
	// Session is the client of the login session. It never reaches the hook.
	Session *client.Client
	// Endpoint is the one Session talks to; EndpointFlag tells it was given on
	// the command line, which allows changing the api_url of hooks.json.
	Endpoint     string
	EndpointFlag bool
	// FileEndpoint is the endpoint of config.yaml, without environment: what the
	// hook uses when hooks.json names none.
	FileEndpoint string
	// Group is the --group flag, nil when not given. "" means no group.
	Group          *string
	DryRun         bool
	UserAgent      string
	Timeout        time.Duration
	ConnectTimeout time.Duration
}

// SetupItem is the outcome for the group or one trigger.
type SetupItem struct {
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// SetupKey is the outcome for the API key. It never holds the key.
type SetupKey struct {
	File   string `json:"file"`
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// SetupConfig is the outcome for hooks.json.
type SetupConfig struct {
	File   string   `json:"file"`
	Status string   `json:"status"`
	Fields []string `json:"fields,omitempty"`
}

// SetupReport is what a setup did, or would do with DryRun.
type SetupReport struct {
	Agent    string      `json:"agent"`
	DryRun   bool        `json:"dry_run"`
	Changed  bool        `json:"changed"`
	Endpoint string      `json:"endpoint"`
	Group    SetupItem   `json:"group"`
	Triggers []SetupItem `json:"triggers"`
	Key      SetupKey    `json:"key"`
	Config   SetupConfig `json:"config"`
	Notes    []string    `json:"notes,omitempty"`

	// Failed: something could not be done. FailedStatus is the HTTP status of
	// the first such failure, 0 when it has none.
	Failed       bool `json:"-"`
	FailedStatus int  `json:"-"`
}

// SetupError stops a setup before it changes anything.
type SetupError struct {
	Status int // HTTP status, 0 when the server did not answer one
	msg    string
	err    error
}

func (e *SetupError) Error() string { return e.msg }
func (e *SetupError) Unwrap() error { return e.err }

func stop(what string, err error) error {
	e := &SetupError{msg: what + ": " + err.Error(), err: err}
	var se statusError
	if errors.As(err, &se) {
		e.Status = int(se)
		if e.Status == http.StatusUnauthorized {
			e.msg += " (run `ostra login`)"
		}
	}
	return e
}

func refuse(format string, args ...any) error {
	return &SetupError{msg: fmt.Sprintf(format, args...)}
}

// Agents lists the supported agents.
func Agents() []string { return slices.Sorted(maps.Keys(adapters)) }

func (r *SetupReport) fail(err error) {
	if r.Failed {
		return
	}
	r.Failed = true
	var se statusError
	if errors.As(err, &se) {
		r.FailedStatus = int(se)
	}
}

func (r *SetupReport) note(format string, args ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, args...))
}

// keyFile is the key file of the config, or the one setup would write.
type keyFile struct {
	path string
	// configured: hooks.json names it.
	configured bool
	exists     bool
	// blocked says why setup may not write it, "" when it may.
	blocked string
	advice  string
	key     string
	// problem says why the file gives no key.
	problem string
}

func inspectKeyFile(configFile, configured, own string) keyFile {
	f := keyFile{path: own, configured: configured != ""}
	if f.configured {
		f.path = keyPath(configFile, configured)
	}
	ours := filepath.Clean(f.path) == filepath.Clean(own)
	remove := "remove " + f.path + " and run setup again"
	if !ours {
		f.blocked = f.path + " is a key file you manage"
		f.advice = fmt.Sprintf("put a valid key in it, or remove \"api_key_file\" from %s and run setup again", configFile)
	}

	info, err := os.Lstat(f.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		f.problem = "there is no key"
		return f
	case err != nil:
		f.problem, f.blocked, f.advice = "cannot read it: "+cause(err), "cannot inspect "+f.path, remove
		return f
	}
	f.exists = true
	if ours && !info.Mode().IsRegular() {
		f.blocked, f.advice = f.path+" is a symlink or not a regular file", remove
	}
	key, _, err := firstKey(f.path)
	switch {
	case err != nil:
		f.problem = "cannot read it: " + cause(err)
		if f.blocked == "" {
			f.blocked, f.advice = "cannot read "+f.path, remove
		}
	case key == "":
		f.problem = "it is empty"
	case !validKey(key):
		f.problem = "it holds characters a key cannot have"
	default:
		f.key = key
	}
	return f
}

type remoteKey struct {
	ID     string   `json:"id"`
	Scopes []string `json:"scopes"`
}

// keyID is the visible part of a key, under which the server lists it.
func keyID(key string) string {
	if len(key) < 11 || !strings.HasPrefix(key, "sk_") {
		return ""
	}
	return key[:11]
}

// covers reports whether scopes allow what the hook does, on every trigger.
func covers(scopes []string) bool {
	has := func(actions ...string) bool {
		return slices.ContainsFunc(actions, func(a string) bool { return slices.Contains(scopes, "trigger:"+a+":*") })
	}
	return has("read", "write", "stats", "share", "admin", "manage") &&
		has("create", "manage") && has("hit", "admin", "manage")
}

// probeKey says whether the current key does the job. bad is why it does not, ""
// when it is to be kept. An error means nothing could be told: the key is not
// proven bad.
func probeKey(o SetupOptions, endpoint, key string) (bad string, badStatus int, note string, err error) {
	s := &settings{endpoint: endpoint, key: key}
	res, err := s.newClient(o.UserAgent, o.Timeout, o.ConnectTimeout).Get("/triggers", map[string]string{"limit": "1"}, nil)
	switch {
	case err != nil:
		return "", 0, "", stop("cannot test the current API key, nothing was changed", transportError(err))
	case res.StatusCode == http.StatusUnauthorized:
		return "it is rejected (401)", res.StatusCode, "", nil
	case res.StatusCode == http.StatusForbidden:
		return "it lacks the trigger:read scope (403)", res.StatusCode, "", nil
	case !res.OK():
		return "", 0, "", stop("cannot test the current API key, nothing was changed", statusError(res.StatusCode))
	}
	keys, err := listAll[remoteKey](o.Session, "/keys")
	if err != nil {
		return "", 0, "", stop("cannot check the scopes of the current API key, nothing was changed", err)
	}
	for _, k := range keys {
		if id := keyID(key); id != "" && k.ID == id {
			if covers(k.Scopes) {
				return "", 0, "", nil
			}
			return "it lacks some of the scopes " + strings.Join(keyScopes, ", "), http.StatusForbidden, "", nil
		}
	}
	return "", 0, "the current key works but is not listed among this account's keys: its scopes are not checked, " +
		"and it may belong to another account", nil
}

// hookConfig is hooks.json as setup reads it.
type hookConfig struct {
	path   string
	fields map[string]json.RawMessage // of the agent, common values included
	apiURL string
	key    string // api_key_file
}

func readHookConfig(agent string) (hookConfig, error) {
	c := hookConfig{path: configPath()}
	refused := func(why string) error {
		return refuse("cannot use %s: %s. Fix or remove it, nothing was changed", c.path, why)
	}
	if _, err := os.Lstat(c.path); errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	fields, err := readFields(c.path, agent)
	if err != nil {
		return c, refused(cause(err))
	}
	// The hook reads a bounded part of the file: a longer one would be cut.
	if info, err := os.Stat(c.path); err != nil || info.Size() > maxConfigSize {
		return c, refused("the file is too large")
	}
	apiURL, urlOK := stringField(fields, "api_url")
	key, keyOK := stringField(fields, "api_key_file")
	if !urlOK || !keyOK {
		return c, refused("api_url and api_key_file must be strings")
	}
	c.fields, c.apiURL, c.key = fields, apiURL, key
	return c, nil
}

// write sets values in the section of the agent and keeps everything else.
func (c hookConfig) write(agent string, set map[string]string) error {
	target := c.path
	if info, err := os.Lstat(c.path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		// A linked config (dotfiles) stays a link.
		resolved, err := filepath.EvalSymlinks(c.path)
		if err != nil {
			return err
		}
		target = resolved
	}
	object := func(raw []byte) (map[string]json.RawMessage, error) {
		m := map[string]json.RawMessage{}
		if len(raw) == 0 || string(raw) == "null" {
			return m, nil
		}
		err := json.Unmarshal(raw, &m)
		return m, err
	}
	data, _, err := readBounded(target, maxConfigSize)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	top, err := object(data)
	if err != nil {
		return err
	}
	agents, err := object(top["agents"])
	if err != nil {
		return err
	}
	section, err := object(agents[agent])
	if err != nil {
		return err
	}
	encode := func(v any) (json.RawMessage, error) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		err := enc.Encode(v)
		return buf.Bytes(), err
	}
	for k, v := range set {
		if section[k], err = encode(v); err != nil {
			return err
		}
	}
	if agents[agent], err = encode(section); err != nil {
		return err
	}
	if top["agents"], err = encode(agents); err != nil {
		return err
	}
	out, err := encode(top)
	if err != nil {
		return err
	}
	return writeFile(target, out)
}

// sectionString is a string value of the agent's section, ok when it is set.
func (c hookConfig) sectionString(agent, name string) (string, bool) {
	var file struct {
		Agents map[string]map[string]json.RawMessage `json:"agents"`
	}
	data, _, err := readBounded(c.path, maxConfigSize)
	if err != nil || json.Unmarshal(data, &file) != nil {
		return "", false
	}
	var v *string
	if json.Unmarshal(file.Agents[agent][name], &v) != nil || v == nil {
		return "", false
	}
	return *v, true
}

// tilde writes a path under the home directory with ~/.
func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rest)
	}
	return path
}

// Setup makes `ostra hook <agent> <event>` work: its triggers, their group, a
// limited API key and hooks.json. An error means nothing was changed; a partial
// failure is in the report.
func Setup(o SetupOptions) (*SetupReport, error) {
	a, ok := adapters[o.Agent]
	if !ok {
		return nil, refuse("unknown agent %q (supported: %s)", o.Agent, strings.Join(Agents(), ", "))
	}
	cfg, err := readHookConfig(o.Agent)
	if err != nil {
		return nil, err
	}

	endpoint := strings.TrimRight(strings.TrimSpace(o.Endpoint), "/")
	if !validEndpoint(endpoint) {
		return nil, refuse("the API endpoint is not a valid http(s) URL")
	}
	// hookURL is where the hook sends today, repoint that it is elsewhere by an
	// explicit api_url.
	hookURL := strings.TrimRight(strings.TrimSpace(o.FileEndpoint), "/")
	repoint := false
	if cfg.apiURL != "" {
		hookURL = apiBase(cfg.apiURL)
		repoint = hookURL != endpoint
		if repoint && !o.EndpointFlag {
			return nil, refuse("%s sends %s to %s, but this command uses %s: pass --endpoint %s "+
				"(logged in there) to keep it, or --endpoint %s to change it. Nothing was changed",
				cfg.path, o.Agent, redacted(hookURL), redacted(endpoint), redacted(hookURL), redacted(endpoint))
		}
	}

	groupName, groupIcon, groupColor := a.Group()
	if o.Group != nil {
		groupName = strings.TrimSpace(*o.Group)
	} else {
		var ok bool
		if groupName, ok = groupOption(cfg.fields, groupName); !ok {
			return nil, refuse(`cannot use %s: "group" must be a string. Nothing was changed`, cfg.path)
		}
	}

	r := &SetupReport{Agent: o.Agent, DryRun: o.DryRun, Endpoint: redacted(endpoint),
		Group:  SetupItem{Name: groupName, Status: StatusNone},
		Config: SetupConfig{File: cfg.path, Status: StatusUnchanged}}

	// Everything is read before anything is created: a partial list must never
	// lead to a creation.
	all, err := listAll[remoteTrigger](o.Session, "/triggers")
	if err != nil {
		return nil, stop("cannot list the triggers, nothing was created", err)
	}
	gid := ""
	if groupName != "" {
		groups, err := listAll[remoteGroup](o.Session, "/groups")
		if err != nil {
			return nil, stop("cannot list the groups, nothing was created", err)
		}
		gid = pickGroup(groups, groupName)
	}

	own := filepath.Join(config.Dir(), "hook-"+o.Agent+".key")
	file := inspectKeyFile(cfg.path, cfg.key, own)
	r.Key = SetupKey{File: file.path, Status: StatusKept}
	bad, badStatus := file.problem, 0
	switch {
	case file.key == "":
	case repoint:
		bad = "it was made for another API URL"
	default:
		var note string
		if bad, badStatus, note, err = probeKey(o, endpoint, file.key); err != nil {
			return nil, err
		}
		if note != "" {
			r.note("%s", note)
		}
	}
	create := bad != "" && file.blocked == ""
	switch {
	case create:
		if file.exists && file.key != "" {
			r.Key.Detail = "the current key is replaced: " + bad
			if id := keyID(file.key); id != "" {
				r.note("the previous key %s is not revoked: `ostra api-keys revoke %s` if nothing else uses it", id, id)
			}
		}
	case bad != "":
		r.Key.Status = StatusFailed
		r.Key.Detail = fmt.Sprintf("%s: %s. It is not replaced: %s", file.blocked, bad, file.advice)
		if badStatus != 0 {
			r.fail(statusError(badStatus))
		} else {
			r.fail(errors.New(bad))
		}
	default:
		r.Key.ID = keyID(file.key)
		if info, err := os.Stat(file.path); err == nil && runtime.GOOS != "windows" && info.Mode().Perm()&0o044 != 0 {
			r.note("the key file %s is readable by other users: run chmod 600 on it", file.path)
		}
	}

	ids := setupTriggers(o, a, r, all, gid, groupIcon, groupColor)

	// hooks.json is written before the key is created: a config that cannot be
	// written leaves no key behind.
	set := map[string]string{}
	if o.Group != nil {
		if v, ok := cfg.sectionString(o.Agent, "group"); !ok || v != groupName {
			set["group"] = groupName
		}
	}
	if hookURL != endpoint {
		set["api_url"] = endpoint
	}
	if cfg.key == "" && (create || r.Key.Status == StatusKept) {
		set["api_key_file"] = tilde(own)
	}
	if len(set) > 0 {
		r.Config.Fields = slices.Sorted(maps.Keys(set))
		switch {
		case o.DryRun:
			r.Config.Status = StatusWouldWrite
		default:
			if err := cfg.write(o.Agent, set); err != nil {
				r.Config.Status = StatusFailed
				r.fail(err)
				r.note("cannot write %s: %s. No API key was created", cfg.path, cause(err))
				if create {
					r.Key.Status, create = StatusFailed, false
					r.Key.Detail = "not created"
				}
			} else {
				r.Config.Status = StatusWritten
				r.Changed = true
			}
		}
	}

	if create {
		if o.DryRun {
			r.Key.Status = StatusWouldCreate
		} else {
			createKey(o, r, file.path)
		}
	}

	if !o.DryRun {
		prime(a, endpoint, ids, r.Key.Status == StatusCreated || r.Key.Status == StatusKept)
	}
	if os.Getenv("OSTRA_HOOK_API_KEY") != "" {
		r.note("OSTRA_HOOK_API_KEY is set in this shell: where the hook sees it, it wins over the key file")
	}
	if os.Getenv("OSTRA_HOOK_CONFIG") != "" {
		r.note("OSTRA_HOOK_CONFIG is set: the hook reads %s only where it sees this variable", cfg.path)
	}
	return r, nil
}

// setupTriggers finds, creates and attaches the triggers of the agent. It
// returns the ids by slug.
func setupTriggers(o SetupOptions, a Adapter, r *SetupReport, all []remoteTrigger, gid, icon, color string) map[string]string {
	name := r.Group.Name
	ungrouped := func(t remoteTrigger) bool { return t.GroupID == nil || *t.GroupID == "" }
	found := map[string]remoteTrigger{}
	needGroup := false
	for _, slug := range a.Slugs() {
		t, ok := pick(all, slug)
		if ok {
			found[slug] = t
		}
		needGroup = needGroup || !ok || ungrouped(t)
	}

	// The group is created only when there is something to put in it.
	switch {
	case name == "":
	case gid != "":
		r.Group.Status, r.Group.ID = StatusFound, gid
	case !needGroup:
	case o.DryRun:
		r.Group.Status = StatusWouldCreate
	default:
		id, created, err := createGroup(o.Session, name, icon, color)
		switch {
		case err != nil:
			r.Group.Status, r.Group.Detail = StatusFailed, err.Error()
			r.fail(err)
		case created:
			gid, r.Group.Status, r.Group.ID = id, StatusCreated, id
			r.Changed = true
		default:
			gid, r.Group.Status, r.Group.ID = id, StatusFound, id
		}
	}
	grouping := name != "" && (gid != "" || r.Group.Status == StatusWouldCreate)

	ids := map[string]string{}
	for _, slug := range a.Slugs() {
		item := SetupItem{Name: slug, Status: StatusFound}
		t, ok := found[slug]
		switch {
		case !ok && o.DryRun:
			item.Status = StatusWouldCreate
		case !ok:
			createTrigger(o, r, &item, slug, gid)
		default:
			item.ID = t.ID
			switch {
			case name != "" && !ungrouped(t) && *t.GroupID != gid:
				item.Status, item.Detail = StatusLeftAlone, "in another group, not moved"
			case grouping && ungrouped(t) && o.DryRun:
				item.Status = StatusWouldAttach
			case grouping && ungrouped(t):
				attachTrigger(o, r, &item, gid)
			}
		}
		if item.ID != "" {
			ids[slug] = item.ID
		}
		r.Triggers = append(r.Triggers, item)
	}
	return ids
}

// refusal is the status of a refused request with the reason the server gives.
func refusal(res *client.Response) string {
	var body struct {
		Message string `json:"message"`
	}
	msg := statusError(res.StatusCode).Error()
	if json.Unmarshal(res.Body, &body) == nil && body.Message != "" {
		msg += ": " + cut(body.Message, 200)
	}
	return msg
}

func createTrigger(o SetupOptions, r *SetupReport, item *SetupItem, slug, gid string) {
	body := map[string]any{"name": slug, "slug": slug}
	if gid != "" {
		body["group_id"] = gid
	}
	res, err := o.Session.Post("/triggers", body, nil)
	switch {
	case err != nil:
		err = transportError(err)
		item.Detail = err.Error() + " (it may have been created: run setup again)"
	case res.OK():
		if item.ID = createdID(res); item.ID != "" {
			item.Status = StatusCreated
			r.Changed = true
			return
		}
		err = errors.New("unexpected answer")
		item.Detail = err.Error()
	case res.StatusCode == http.StatusConflict:
		// Created meanwhile, or the slug belongs to someone else.
		all, lerr := listAll[remoteTrigger](o.Session, "/triggers")
		if t, ok := pick(all, slug); lerr == nil && ok {
			item.ID, item.Status = t.ID, StatusFound
			return
		}
		err = statusError(res.StatusCode)
		item.Detail = "the slug is taken by a trigger you cannot see (slugs are unique across the whole instance, HTTP 409)"
	case gid != "" && (res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusForbidden):
		// The group is refused: the trigger matters more.
		createTrigger(o, r, item, slug, "")
		if item.Status == StatusCreated {
			item.Detail = "without group: " + refusal(res)
			r.fail(statusError(res.StatusCode))
		}
		return
	default:
		err = statusError(res.StatusCode)
		item.Detail = refusal(res)
	}
	item.Status = StatusFailed
	r.fail(err)
}

func attachTrigger(o SetupOptions, r *SetupReport, item *SetupItem, gid string) {
	res, err := o.Session.Patch("/triggers/"+item.ID, map[string]any{"group_id": gid}, nil)
	switch {
	case err != nil:
		err = transportError(err)
		item.Detail = "not attached to the group: " + err.Error()
	case res.OK():
		item.Status = StatusAttached
		r.Changed = true
		return
	default:
		err = statusError(res.StatusCode)
		item.Detail = "not attached to the group: " + refusal(res)
	}
	item.Status = StatusFailed
	r.fail(err)
}

// createKey creates the key of the hook and writes it to path. A key that cannot
// be stored is revoked. Nothing here reports a body or the key.
func createKey(o SetupOptions, r *SetupReport, path string) {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown host"
	}
	name := fmt.Sprintf("ostra hook %s (%s)", o.Agent, cut(host, 60))
	r.Key.Name = name
	failed := func(err error, format string, args ...any) {
		r.Key.Status, r.Key.Detail = StatusFailed, fmt.Sprintf(format, args...)
		r.fail(err)
	}
	unsure := fmt.Sprintf("check `ostra api-keys list` for %q and revoke it", name)

	res, err := o.Session.Post("/keys", map[string]any{"name": name, "scopes": keyScopes}, nil)
	if err != nil {
		err = transportError(err)
		failed(err, "not stored: %s. It may have been created: %s", err, unsure)
		return
	}
	if !res.OK() {
		failed(statusError(res.StatusCode), "not created: HTTP %d", res.StatusCode)
		return
	}
	r.Changed = true
	var created struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if json.Unmarshal(res.Body, &created) != nil {
		created.ID, created.Key = "", ""
	}
	if created.ID == "" {
		created.ID = keyID(created.Key)
	}

	var werr error
	if created.Key == "" || !validKey(created.Key) {
		werr = errors.New("the server answered no usable key")
	} else {
		werr = storeKey(path, created.Key)
	}
	if werr == nil {
		r.Key.Status, r.Key.ID = StatusCreated, created.ID
		return
	}
	why := cause(werr)
	if created.ID == "" {
		failed(werr, "cannot store it: %s. A key was created: %s", why, unsure)
		return
	}
	r.Key.ID = created.ID
	res, err = o.Session.Delete("/keys/"+created.ID, nil, nil)
	if err != nil || !res.OK() {
		failed(werr, "cannot write %s: %s. The new key %s could not be revoked: run `ostra api-keys revoke %s`",
			path, why, created.ID, created.ID)
		return
	}
	failed(werr, "cannot write %s: %s. The new key was revoked", path, why)
}

// storeKey replaces path, unless something else than a file is there.
func storeKey(path, key string) error {
	info, err := os.Lstat(path)
	switch {
	case err == nil && !info.Mode().IsRegular():
		return errors.New("not a regular file")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return writeFile(path, []byte(key+"\n"))
}

// prime fills the trigger cache of the hook, so that the first event has nothing
// to resolve. keyOK forgets what the previous key was refused.
func prime(a Adapter, endpoint string, ids map[string]string, keyOK bool) {
	st := newStore(a.Name(), endpoint)
	if keyOK {
		for _, path := range []string{st.failFile(), st.createFile(), st.stampFile()} {
			_ = os.Remove(path)
		}
	}
	if len(ids) == 0 {
		return
	}
	if cache := st.read(); !cache.stale() && maps.Equal(cache.Triggers, ids) {
		return
	}
	// Best effort: without the cache the hook resolves by itself.
	_ = writeJSON(st.cacheFile(), triggerCache{FetchedAt: time.Now().Unix(), Triggers: ids})
}

// redacted is a URL without the credentials it may hold.
func redacted(u string) string {
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	parsed.User = nil
	return parsed.String()
}
