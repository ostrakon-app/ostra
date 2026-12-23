package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ostrakon-app/ostra/internal/config"
	"github.com/ostrakon-app/ostra/internal/faillog"
)

const (
	configName    = "hooks.json"
	maxConfigSize = 1 << 20
	maxKeySize    = 4096
)

// privacy is how much of the local context an event carries.
type privacy struct {
	cwd, file  string // none, name, relative or full
	host, user bool
}

// settings is the effective configuration of one agent.
type settings struct {
	path     string // the config file
	endpoint string // API base URL, /api/v1 included
	key      string
	privacy  privacy
	rules    []string // domain rules
	prices   PriceTable
	long     int64 // long context threshold
	noCost   bool  // the user prices are unreadable: no cost is better than a wrong one
	group    string
	icon     string
	color    string

	failLog  string
	failMax  int
	logWait  time.Duration // 0: wait for the log lock
	disabled bool          // the config file cannot be trusted: send nothing
	problems []string      // shown at SessionStart
	// setupHelps: `ostra hook setup` fixes one of the problems.
	setupHelps bool
}

// ready reports whether events can be sent.
func (s *settings) ready() bool { return !s.disabled && s.endpoint != "" && s.key != "" }

func (s *settings) problem(format string, args ...any) {
	s.problems = append(s.problems, fmt.Sprintf(format, args...))
}

// configPath is $OSTRA_HOOK_CONFIG, else hooks.json in the ostra config dir.
func configPath() string {
	if p := os.Getenv("OSTRA_HOOK_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(config.Dir(), configName)
}

func expandHome(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, rest)
	}
	return p
}

// readBounded reads a regular file of at most limit bytes. A pipe or a device
// would block the hook, so anything else is refused.
func readBounded(path string, limit int64) ([]byte, fs.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit))
	return data, info, err
}

// cause is an I/O error without the path, which the message already names.
func cause(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// readFields returns the common keys of the config file, those of the agent's
// section over them.
func readFields(path, agent string) (map[string]json.RawMessage, error) {
	data, _, err := readBounded(path, maxConfigSize)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && os.Getenv("OSTRA_HOOK_CONFIG") == "" {
			return nil, nil
		}
		return nil, errors.New(cause(err))
	}
	object := func(raw []byte, what string) (map[string]json.RawMessage, error) {
		var m map[string]json.RawMessage
		if !isJSONObject(raw) || json.Unmarshal(raw, &m) != nil {
			return nil, fmt.Errorf("%s is not a valid JSON object", what)
		}
		return m, nil
	}
	fields, err := object(data, "the file")
	if err != nil {
		return nil, err
	}
	if raw, ok := fields["agents"]; ok && string(raw) != "null" {
		all, err := object(raw, `"agents"`)
		if err != nil {
			return nil, err
		}
		if raw, ok = all[agent]; ok && string(raw) != "null" {
			section, err := object(raw, fmt.Sprintf(`"agents.%s"`, agent))
			if err != nil {
				return nil, err
			}
			for k, v := range section {
				if string(v) != "null" || k == "group" {
					fields[k] = v
				}
			}
		}
	}
	return fields, nil
}

func stringField(fields map[string]json.RawMessage, name string) (string, bool) {
	raw, ok := fields[name]
	if !ok || string(raw) == "null" {
		return "", true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return strings.TrimSpace(s), true
}

// privacyOption reads one privacy field. An invalid value takes the minimal
// value of that field and is reported.
func (s *settings) privacyOption(fields map[string]json.RawMessage, name, minimal string, allowed ...string) string {
	v, ok := stringField(fields, name)
	v = strings.ToLower(v)
	if ok && v == "" {
		return ""
	}
	if ok && slices.Contains(allowed, v) {
		return v
	}
	s.problem("invalid value for %q (%s): using %s", name, strings.Join(allowed, "|"), minimal)
	return minimal
}

func (s *settings) readPrivacy(fields map[string]json.RawMessage) {
	p := privacy{cwd: "name", file: "name", host: true, user: true}
	switch s.privacyOption(fields, "detail", "minimal", "minimal", "paths", "full") {
	case "paths":
		p.cwd, p.file = "relative", "relative"
	case "full":
		p.cwd, p.file = "full", "full"
	}
	if v := s.privacyOption(fields, "cwd", "name", "none", "name", "relative", "full"); v != "" {
		p.cwd = v
	}
	if v := s.privacyOption(fields, "file", "name", "none", "name", "relative", "full"); v != "" {
		p.file = v
	}
	p.host = s.privacyOption(fields, "host", "on", "on", "off") != "off"
	p.user = s.privacyOption(fields, "user", "on", "on", "off") != "off"
	s.privacy = p
}

// apiBase normalizes an api_url into the API base URL.
func apiBase(u string) string {
	u = strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(u, "/"), "/api/v1"), "/")
	if u == "" {
		return ""
	}
	if !strings.Contains(u, "://") {
		u = "https://" + u
	}
	return u + "/api/v1"
}

func validEndpoint(u string) bool {
	parsed, err := url.Parse(u)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

// loadSettings reads the configuration of an agent. It never looks at the login
// session nor at ostra's own API key.
func loadSettings(a Adapter) *settings {
	name, icon, color := a.Group()
	s := &settings{
		path: configPath(), group: name, icon: icon, color: color,
		failLog: faillog.DefaultPath(), failMax: config.DefaultFailLogMaxLines,
		prices: a.Prices(), long: a.LongContext(),
	}

	// ostra's own config gives the failure log and the default endpoint only.
	ostraCfg, err := config.Load()
	if err != nil {
		ostraCfg = config.New()
	}
	_ = ostraCfg.ApplyEnv()
	if ostraCfg.FailLog != "" {
		s.failLog = ostraCfg.FailLog
	}
	s.failMax = ostraCfg.FailLogMaxLines

	fields, err := readFields(s.path, a.Name())
	if err != nil {
		s.disabled = true
		s.problem("cannot use %s: %v. No event is sent", s.path, err)
		return s
	}
	s.readPrivacy(fields)

	apiURL, urlOK := stringField(fields, "api_url")
	keyFile, keyOK := stringField(fields, "api_key_file")
	if !urlOK || !keyOK {
		s.disabled = true
		s.problem("cannot use %s: api_url and api_key_file must be strings. No event is sent", s.path)
		return s
	}

	group, ok := groupOption(fields, s.group)
	s.group = group
	if !ok {
		s.problem(`"group" must be a string: no group is managed`)
	}
	if raw, ok := fields["domain_rules"]; ok {
		var one string
		var many []string
		switch {
		case json.Unmarshal(raw, &one) == nil:
			many = []string{one}
		case json.Unmarshal(raw, &many) == nil:
		default:
			s.problem(`"domain_rules" must be a string or an array of strings: ignored`)
		}
		for _, entry := range many {
			s.rules = append(s.rules, strings.FieldsFunc(entry, func(r rune) bool { return r == ';' || r == '\n' })...)
		}
	}
	if raw, ok := fields["prices"]; ok && string(raw) != "null" {
		var user PriceTable
		if json.Unmarshal(raw, &user) != nil {
			s.noCost = true
			s.problem(`"prices" is not a price table: no cost is sent`)
		} else {
			s.prices = s.prices.merge(user)
		}
	}

	switch {
	case apiURL != "":
		s.endpoint = apiBase(apiURL)
	default:
		s.endpoint = strings.TrimRight(strings.TrimSpace(ostraCfg.Endpoint), "/")
	}
	if s.endpoint != "" && !validEndpoint(s.endpoint) {
		s.endpoint = ""
		s.problem("the API URL is not a valid http(s) URL")
	} else if s.endpoint == "" {
		s.setupHelps = true
		s.problem("no API URL: set api_url in %s, or ostra's endpoint", s.path)
	}

	s.readKey(a.Name(), keyFile)
	return s
}

// groupOption is the group of the config, def when it names none. "" means no
// group; ok is false for a value that is not a string.
func groupOption(fields map[string]json.RawMessage, def string) (group string, ok bool) {
	raw, found := fields["group"]
	if !found {
		return def, true
	}
	if string(raw) == "null" {
		return "", true
	}
	if json.Unmarshal(raw, &group) != nil {
		return "", false
	}
	return strings.TrimSpace(group), true
}

// keyPath is where an api_key_file of the config file points to.
func keyPath(configFile, keyFile string) string {
	keyFile = expandHome(keyFile)
	if !filepath.IsAbs(keyFile) {
		keyFile = filepath.Join(filepath.Dir(configFile), keyFile)
	}
	return keyFile
}

// firstKey reads the key of a key file: its first non-empty line, "" when none.
func firstKey(path string) (string, fs.FileInfo, error) {
	data, info, err := readBounded(path, maxKeySize)
	if err != nil {
		return "", nil, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line, info, nil
		}
	}
	return "", info, nil
}

func validKey(key string) bool {
	return !strings.ContainsFunc(key, func(r rune) bool { return r < 0x21 || r > 0x7e })
}

func (s *settings) readKey(agent, keyFile string) {
	if key := strings.TrimSpace(os.Getenv("OSTRA_HOOK_API_KEY")); key != "" {
		s.setKey(key)
		return
	}
	if keyFile == "" {
		s.setupHelps = true
		s.problem("no API key: set api_key_file in %s, or OSTRA_HOOK_API_KEY", s.path)
		return
	}
	keyFile = keyPath(s.path, keyFile)
	if s.foreignKey(agent, keyFile) {
		return
	}
	key, info, err := firstKey(keyFile)
	if err != nil {
		s.setupHelps = true
		s.problem("cannot read the API key file %s: %s", keyFile, cause(err))
		return
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o044 != 0 {
		s.problem("the API key file %s is readable by other users: run chmod 600 on it", keyFile)
	}
	if key == "" {
		s.setupHelps = true
		s.problem("the API key file %s is empty", keyFile)
		return
	}
	s.setKey(key)
}

// foreignKey reports, as a problem, a key file of setup that is not for the
// server in use: its key is not read, so never sent there.
func (s *settings) foreignKey(agent, path string) bool {
	if _, ofAServer := setupKeyFile(agent, path); !ofAServer || s.endpoint == "" {
		return false
	}
	url := redacted(s.endpoint)
	// Not setupHelps: setup needs --endpoint here.
	switch {
	case filepath.Base(path) != filepath.Base(ownKeyFile(agent, s.endpoint)):
	case linksToOtherServer(path):
		// api_url is right and setup never replaces a link.
		s.problem("the API key file %s links to the key of another server than %s, so it is not sent there. "+
			"Remove that link, run `ostra login --endpoint %s` then `ostra hook setup %s --endpoint %s`, "+
			"which makes a new key there", path, url, url, agent, url)
		return true
	default:
		return false
	}
	s.problem("the API key file %s was made by setup for another server than %s, so it is not sent there. "+
		"Run `ostra login --endpoint %s` then "+
		"`ostra hook setup %s --endpoint %s`, which makes a new key there if it has none (the previous one "+
		"is not revoked), or restore \"api_url\" in %s", path, url, url, agent, url, s.path)
	return true
}

func (s *settings) setKey(key string) {
	if !validKey(key) {
		s.setupHelps = true
		s.problem("the API key holds characters a key cannot have")
		return
	}
	s.key = key
}
