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
	"github.com/ostrakon-app/ostra/internal/faillog"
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
	StatusShared      = "shared"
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
	// FileEndpoint is the endpoint of config.yaml, without environment: the
	// server of a key when hooks.json names no api_url.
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

	// EndpointFlag completes the ostra commands advised about this setup.
	EndpointFlag string `json:"-"`

	// Failed: something could not be done. FailedStatus is the HTTP status of
	// the first such failure, 0 when it has none; TimedOut tells it was a
	// timeout.
	Failed       bool `json:"-"`
	FailedStatus int  `json:"-"`
	TimedOut     bool `json:"-"`
	// Unconfirmed: nothing failed, but a trigger may refuse the events.
	Unconfirmed bool `json:"-"`
	// sessionLost: the login session was rejected on the way.
	sessionLost bool
}

// SetupError stops a setup before it changes anything.
type SetupError struct {
	Status int // HTTP status, 0 when the server did not answer one
	msg    string
	err    error
}

func (e *SetupError) Error() string { return e.msg }
func (e *SetupError) Unwrap() error { return e.err }

// endpointFlag completes the ostra commands setup advises: "" when they reach
// its server without it.
func (o SetupOptions) endpointFlag() string {
	endpoint := strings.TrimRight(strings.TrimSpace(o.Endpoint), "/")
	target := serverID(endpoint)
	env := strings.TrimSpace(os.Getenv("OSTRA_ENDPOINT"))
	if o.FileEndpoint != "" && serverID(o.FileEndpoint) == target && (env == "" || serverID(env) == target) {
		return ""
	}
	return " --endpoint " + redacted(endpoint)
}

func (o SetupOptions) stop(what string, err error) error {
	e := &SetupError{msg: what + ": " + err.Error(), err: err}
	var se statusError
	if errors.As(err, &se) {
		e.Status = int(se)
		if e.Status == http.StatusUnauthorized {
			e.msg += " (run `ostra login" + o.endpointFlag() + "`)"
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
	var se statusError
	status := 0
	if errors.As(err, &se) {
		status = int(se)
	}
	r.sessionLost = r.sessionLost || status == http.StatusUnauthorized
	if r.Failed {
		return
	}
	r.Failed = true
	r.FailedStatus = status
	r.TimedOut = errors.Is(err, client.ErrTimeout)
}

func (r *SetupReport) note(format string, args ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, args...))
}

// keyFile is the key file of the config, or one setup would write.
type keyFile struct {
	path string
	// ours: setup writes it. ofAServer: its name tells which server it is for.
	ours, ofAServer bool
	exists          bool
	// blocked says why setup may not write it, "" when it may.
	blocked string
	advice  string
	key     string
	// problem says why the file gives no key.
	problem string
	// unreadable: there is something, which may be a key.
	unreadable bool
}

func inspectKeyFile(agent, configFile, path string) keyFile {
	f := keyFile{path: path}
	f.ours, f.ofAServer = setupKeyFile(agent, path)
	remove := "remove " + f.path + " and run setup again"
	if !f.ours {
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
		f.unreadable = true
		return f
	}
	f.exists = true
	if f.ours && !info.Mode().IsRegular() {
		f.blocked, f.advice = f.path+" is a symlink or not a regular file", remove
	}
	if f.ofAServer && linksToOtherServer(f.path) {
		f.problem, f.unreadable = "it links to the key of another server", true
		return f
	}
	key, _, err := firstKey(f.path)
	switch {
	case err != nil:
		f.problem, f.unreadable = "cannot read it: "+cause(err), true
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
		return "", 0, "", o.stop("cannot test the current API key, nothing was changed", transportError(err))
	case res.StatusCode == http.StatusUnauthorized:
		return "it is rejected (401)", res.StatusCode, "", nil
	case res.StatusCode == http.StatusForbidden:
		return "it lacks the trigger:read scope (403)", res.StatusCode, "", nil
	case !res.OK():
		return "", 0, "", o.stop("cannot test the current API key, nothing was changed", statusError(res.StatusCode))
	}
	keys, err := listAll[remoteKey](o.Session, "/keys")
	if err != nil {
		return "", 0, "", o.stop("cannot check the scopes of the current API key, nothing was changed", err)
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
	info, err := os.Stat(c.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return c, refused("it is a link to a missing file")
	case err != nil:
		return c, refused(cause(err))
	case info.Size() > maxConfigSize:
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

// lockSetup keeps two setups from creating a key each. The system releases the
// lock with the process, so a killed setup leaves none behind.
func lockSetup() (unlock func(), ok bool, err error) {
	dir := config.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	return faillog.TryLock(filepath.Join(dir, "hook-setup.lock"))
}

// Setup makes `ostra hook <agent> <event>` work: its triggers, their group, a
// limited API key and hooks.json. An error means nothing was changed; a partial
// failure is in the report.
func Setup(o SetupOptions) (*SetupReport, error) {
	a, ok := adapters[o.Agent]
	if !ok {
		return nil, refuse("unknown agent %q (supported: %s)", o.Agent, strings.Join(Agents(), ", "))
	}
	// Held from the reading of hooks.json and the key to the writing of both.
	var lockErr error
	if !o.DryRun {
		unlock, ok, err := lockSetup()
		switch {
		case err != nil:
			// Without a config directory to lock, no key can be stored in it.
			lockErr = err
		case !ok:
			return nil, refuse("another `ostra hook setup` is running: wait for it, then run setup again. " +
				"Nothing was changed")
		default:
			defer unlock()
		}
	}
	cfg, err := readHookConfig(o.Agent)
	if err != nil {
		return nil, err
	}

	endpoint := strings.TrimRight(strings.TrimSpace(o.Endpoint), "/")
	if !validEndpoint(endpoint) {
		return nil, refuse("the API endpoint is not a valid http(s) URL")
	}
	// It goes to api_url, which the hook completes with /api/v1.
	if apiBase(endpoint) != endpoint {
		return nil, refuse("the hook needs an API endpoint ending with /api/v1, not %s", redacted(endpoint))
	}
	// The key the hook has today, and the server it was made for. Only that
	// server ever gets it.
	var current keyFile
	if cfg.key != "" {
		current = inspectKeyFile(o.Agent, cfg.path, keyPath(cfg.path, cfg.key))
	}
	envKey := strings.TrimSpace(os.Getenv("OSTRA_HOOK_API_KEY")) != ""
	hasKey := envKey || current.key != "" || current.unreadable
	boundURL := cfg.apiURL
	if boundURL == "" {
		// The environment is not a record of where a key was made.
		boundURL = strings.TrimSpace(o.FileEndpoint)
	}
	target := serverID(endpoint)
	// A key file of another server, whatever hooks.json says next to it.
	stray := current.ofAServer && current.key != "" &&
		filepath.Base(current.path) != filepath.Base(ownKeyFile(o.Agent, boundURL))
	elsewhere := boundURL != "" && serverID(boundURL) != target
	// moving: a key exists and it is not known to be for this server.
	moving := hasKey && (boundURL == "" || elsewhere || stray)
	// repoint: hooks.json or its key change server.
	repoint := moving || cfg.apiURL != "" && elsewhere

	if repoint && !o.EndpointFlag {
		switch {
		case boundURL == "":
			return nil, refuse("%s names no api_url and ostra's config file no endpoint: the server of the %s "+
				"API key is unknown, so it is not sent anywhere. Add \"api_url\" to %s with that server to keep "+
				"the key, or pass --endpoint <url> to make a new one there. Nothing was changed",
				cfg.path, o.Agent, cfg.path)
		case !elsewhere:
			return nil, refuse("%s holds the key of another server than %s: pass --endpoint %s to make a key "+
				"for it. Nothing was changed", current.path, redacted(endpoint), redacted(endpoint))
		}
		bound := redacted(apiBase(boundURL))
		return nil, refuse("%s sends %s to %s, but this command uses %s: pass --endpoint %s "+
			"(logged in there) to keep it, or --endpoint %s to change it. Nothing was changed",
			cfg.path, o.Agent, bound, redacted(endpoint), bound, redacted(endpoint))
	}
	if moving && envKey {
		return nil, refuse("OSTRA_HOOK_API_KEY is set and wins over the key file: the hook would send it to %s, "+
			"which it is not known to be made for. Unset it and run setup again. Nothing was changed",
			redacted(endpoint))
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

	r := &SetupReport{Agent: o.Agent, DryRun: o.DryRun, Endpoint: redacted(endpoint), EndpointFlag: o.endpointFlag(),
		Group:  SetupItem{Name: groupName, Status: StatusNone},
		Config: SetupConfig{File: cfg.path, Status: StatusUnchanged}}

	if lockErr != nil {
		r.note("cannot lock the setup (%s): do not run two at once", cause(lockErr))
	}

	// Everything is read before anything is created: a partial list must never
	// lead to a creation.
	all, err := listTriggers(o.Session)
	if err != nil {
		return nil, o.stop("cannot list the triggers, nothing was created", err)
	}
	gid := ""
	if groupName != "" {
		groups, err := listAll[remoteGroup](o.Session, "/groups")
		if err != nil {
			return nil, o.stop("cannot list the groups, nothing was created", err)
		}
		gid = pickGroup(groups, groupName)
	}

	// probe says why f gives no key that does the job, "" when it does. A key is
	// only tested, so only sent, when f is for this server.
	probe := func(f keyFile) (bad string, status int, note string, err error) {
		if f.key == "" {
			return f.problem, 0, "", nil
		}
		return probeKey(o, endpoint, f.key)
	}
	own := ownKeyFile(o.Agent, endpoint)
	file, fromConfig := current, cfg.key != "" && !moving
	// A managed key file is never left for one of setup.
	if !fromConfig && (cfg.key == "" || current.ours) {
		file = inspectKeyFile(o.Agent, cfg.path, own)
	}
	var bad, note string
	var badStatus int
	if moving && cfg.key != "" && !current.ours {
		bad = "it was made for another server"
		file.advice = fmt.Sprintf("remove \"api_key_file\" from %s and run setup again, "+
			"or change it together with \"api_url\" by hand", cfg.path)
	} else {
		if bad, badStatus, note, err = probe(file); err != nil {
			return nil, err
		}
		// A key of setup that does not do is replaced in the file of this server,
		// which may already hold one that does.
		if bad != "" && file.ours && !sameKeyFile(file.path, own) {
			file = inspectKeyFile(o.Agent, cfg.path, own)
			replaced := bad
			if bad, badStatus, note, err = probe(file); err != nil {
				return nil, err
			}
			if bad != "" && file.key == "" {
				bad = replaced
			}
		}
	}
	if note != "" {
		r.note("%s", note)
	}
	r.Key = SetupKey{File: file.path, Status: StatusKept}
	create := bad != "" && file.blocked == ""
	switch {
	case create:
		switch {
		case moving:
			r.Key.Detail = "the current key is not known to be for this server: it is not sent there"
		case current.key != "" || current.unreadable || envKey && file.key != "":
			r.Key.Detail = "the current key is replaced: " + bad
		case envKey:
			r.Key.Detail = "the key of OSTRA_HOOK_API_KEY is not checked"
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

	if create {
		if o.DryRun {
			r.Key.Status = StatusWouldCreate
		} else {
			createKey(o, r, file.path)
		}
	}
	stored := r.Key.Status != StatusFailed

	// hooks.json is written last and in one rename: until then the hook keeps
	// its URL and its key, and a move that stores no key changes nothing.
	set := map[string]string{}
	if o.Group != nil {
		if v, ok := cfg.sectionString(o.Agent, "group"); !ok || v != groupName {
			set["group"] = groupName
		}
	}
	hookURL := boundURL
	switched := false
	if stored {
		keyRef := cfg.key
		if cfg.key == "" || file.path != current.path {
			keyRef = tilde(file.path)
		}
		switched = cfg.key != "" && keyRef != cfg.key
		hookURL = cfg.apiURL
		if cfg.apiURL == "" || serverID(cfg.apiURL) != target {
			hookURL = endpoint
		}
		// Always together: a key never changes without its URL.
		if hookURL != cfg.apiURL || keyRef != cfg.key {
			set["api_url"], set["api_key_file"] = hookURL, keyRef
		}
	} else if repoint {
		clear(set)
		r.note("%s was not changed: the hook keeps its server and key", cfg.path)
	}
	written := true
	if len(set) > 0 {
		r.Config.Fields = slices.Sorted(maps.Keys(set))
		if o.DryRun {
			r.Config.Status = StatusWouldWrite
		} else if err := cfg.write(o.Agent, set); err != nil {
			written = false
			r.Config.Status = StatusFailed
			r.fail(err)
			r.note("cannot write %s: %s", cfg.path, cause(err))
			// A new key the hook would not read is an orphan.
			inUse := !repoint && cfg.key != "" && file.path == current.path
			if r.Key.Status == StatusCreated && !inUse {
				_ = os.Remove(file.path)
				r.Key.Status = StatusFailed
				r.Key.Detail = fmt.Sprintf("cannot write %s: %s", cfg.path, revoke(o, r.Key.ID))
			}
		} else {
			r.Config.Status = StatusWritten
			r.Changed = true
		}
	}

	// A key that is no longer used is still valid on its server.
	unused := func(key, server string) {
		id := keyID(key)
		if id == "" || id == r.Key.ID {
			return
		}
		flag := server
		if server == "" {
			server, flag = "an unknown server", "<its API URL>"
		}
		r.note("the previous key %s, made for %s, is not revoked: `ostra api-keys revoke %s --endpoint %s` "+
			"(logged in there) if nothing else uses it", id, server, id, flag)
	}
	created := r.Key.Status == StatusCreated
	if created || switched && written && !o.DryRun {
		server := ""
		if boundURL != "" && !stray {
			server = redacted(apiBase(boundURL))
		}
		unused(current.key, server)
		if cfg.key != "" && file.path != current.path {
			r.note("%s is left in place, the hook no longer reads it", current.path)
		}
	}
	// The file of this server held a key that did not do.
	if created && file.path != current.path {
		unused(file.key, redacted(endpoint))
	}

	if !o.DryRun {
		// The cache belongs to the URL the hook sends to.
		if hookURL == "" || serverID(hookURL) != target {
			hookURL = endpoint
		}
		prime(a, apiBase(hookURL), ids, r.Key.Status == StatusCreated || r.Key.Status == StatusKept)
	}
	if r.sessionLost {
		r.note("the login session was rejected (401): run `ostra login%s`, then setup again", o.endpointFlag())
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
		needGroup = needGroup || !ok || ungrouped(t) && !t.Shared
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
			case t.Shared:
				r.shared(&item)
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

// listTriggers lists the triggers the account sees. The list without owner mixes
// those shared with it into its own: Shared tells them apart.
func listTriggers(c *client.Client) ([]remoteTrigger, error) {
	all, err := listAll[remoteTrigger](c, "/triggers")
	if err != nil || len(all) == 0 {
		return all, err
	}
	return markShared(c, all)
}

func markShared(c *client.Client, all []remoteTrigger) ([]remoteTrigger, error) {
	own, err := listAll[remoteTrigger](c, "/triggers", map[string]string{"owner": "personal"})
	if err != nil {
		return nil, err
	}
	owned := map[string]bool{}
	for _, t := range own {
		owned[t.ID] = true
	}
	for i := range all {
		all[i].Shared = !owned[all[i].ID]
	}
	return all, nil
}

// shared reports a trigger of another owner: it is left as it is, and nothing
// tells whether the account may send it events.
func (r *SetupReport) shared(item *SetupItem) {
	r.Unconfirmed = true
	item.Status = StatusShared
	item.Detail = "not yours: whether you have the hit permission on it cannot be checked. Ask its owner for " +
		"it, or to rename or delete the trigger so that setup creates yours (slugs are unique across the instance)"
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
		all, lerr := listTriggers(o.Session)
		if lerr != nil {
			err = lerr
			item.Detail = "HTTP 409, then the triggers could not be listed: " + lerr.Error() + " (run setup again)"
			break
		}
		if t, ok := pick(all, slug); ok {
			item.ID, item.Status = t.ID, StatusFound
			if t.Shared {
				r.shared(item)
			}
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
	unsure := fmt.Sprintf("check `ostra api-keys list%s` for %q and revoke it", o.endpointFlag(), name)

	res, err := o.Session.Post("/keys", map[string]any{"name": name, "scopes": keyScopes}, nil)
	if err != nil {
		err = transportError(err)
		failed(err, "not stored: %s. It may have been created: %s", err, unsure)
		return
	}
	// A gateway that gave up says nothing about what the server did.
	if res.StatusCode == http.StatusBadGateway || res.StatusCode == http.StatusGatewayTimeout {
		failed(statusError(res.StatusCode), "not stored: HTTP %d. It may have been created: %s", res.StatusCode, unsure)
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
	failed(werr, "cannot write %s: %s. %s", path, why, revoke(o, created.ID))
}

// revoke revokes a new key that will not be used and says how it went.
func revoke(o SetupOptions, id string) string {
	if id == "" {
		return "The new key has no id: check `ostra api-keys list" + o.endpointFlag() + "` and revoke it"
	}
	res, err := o.Session.Delete("/keys/"+id, nil, nil)
	if err != nil || !res.OK() {
		login := ""
		if err == nil && res.StatusCode == http.StatusUnauthorized {
			login = "`ostra login" + o.endpointFlag() + "`, then "
		}
		return fmt.Sprintf("The new key %s could not be revoked: run %s`ostra api-keys revoke %s%s`",
			id, login, id, o.endpointFlag())
	}
	return "The new key was revoked"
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
