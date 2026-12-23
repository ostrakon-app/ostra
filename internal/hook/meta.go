package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// isJSONObject reports whether data is one valid JSON object.
func isJSONObject(data []byte) bool {
	data = bytes.TrimSpace(data)
	return len(data) > 0 && data[0] == '{' && json.Valid(data)
}

// cut keeps at most n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// repo is the git checkout around a directory.
type repo struct{ root, gitDir string }

// findRepo walks up from dir to the closest .git, without running git.
func findRepo(dir string) (repo, bool) {
	if !filepath.IsAbs(dir) {
		return repo{}, false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return repo{}, false
	}
	for d := filepath.Clean(dir); ; {
		dot := filepath.Join(d, ".git")
		if info, err := os.Stat(dot); err == nil {
			if info.IsDir() {
				return repo{d, dot}, true
			}
			// A worktree or a submodule: .git is a file pointing at the git dir.
			data, _, err := readBounded(dot, 4096)
			if target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: "); err == nil && ok {
				if !filepath.IsAbs(target) {
					target = filepath.Join(d, target)
				}
				return repo{d, target}, true
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return repo{}, false
		}
		d = parent
	}
}

func (r repo) branch() string {
	data, _, err := readBounded(filepath.Join(r.gitDir, "HEAD"), 4096)
	if err != nil {
		return ""
	}
	name, _ := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: refs/heads/")
	return name
}

var (
	ticketRe = regexp.MustCompile(`^([A-Za-z]+)-([0-9]+)($|[-/_])`)
	relRe    = regexp.MustCompile(`\{rel:([0-9]+)\}`)
)

func ticket(cwd string) string {
	if t := os.Getenv("OSTRAKON_TICKET"); t != "" {
		return t
	}
	r, ok := findRepo(cwd)
	if !ok {
		return ""
	}
	m := ticketRe.FindStringSubmatch(r.branch())
	if m == nil {
		return ""
	}
	return strings.ToUpper(m[1]) + "-" + m[2]
}

// domain is the first matching user rule, else project:<repo>, else unknown.
func domain(cwd string, rules []string) string {
	slashed := filepath.ToSlash(cwd)
	for _, rule := range rules {
		prefix, dom, ok := strings.Cut(rule, "=")
		prefix = strings.TrimSuffix(strings.TrimSpace(prefix), "/")
		dom = strings.TrimSpace(dom)
		if !ok || prefix == "" || dom == "" {
			continue
		}
		rel, under := strings.CutPrefix(slashed, prefix)
		if !under || (rel != "" && rel[0] != '/') {
			continue
		}
		rel = strings.Trim(rel, "/")
		if m := relRe.FindStringSubmatch(dom); m != nil {
			n, err := strconv.Atoi(m[1])
			parts := strings.Split(rel, "/")
			if err != nil || n < 1 || rel == "" || len(parts) < n {
				continue
			}
			dom = strings.ReplaceAll(dom, m[0], strings.Join(parts[:n], "/"))
		}
		return dom
	}
	if _, after, ok := strings.Cut(slashed, "/github.com/"); ok {
		if parts := strings.Split(after, "/"); len(parts) >= 2 && parts[1] != "" {
			return "project:" + parts[1]
		}
	}
	if r, ok := findRepo(cwd); ok {
		return "project:" + filepath.Base(r.root)
	}
	return "unknown"
}

func base(p string) string {
	p = strings.TrimRight(p, `/`+string(filepath.Separator))
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

// within returns p relative to root, when p is inside it.
func within(root, p string) (string, bool) {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func reduceCWD(mode, cwd string) string {
	switch mode {
	case "full":
		return cwd
	case "relative":
		if r, ok := findRepo(cwd); ok {
			if rel, ok := within(r.root, cwd); ok {
				return rel
			}
		}
	case "name":
		if r, ok := findRepo(cwd); ok {
			return base(r.root)
		}
	}
	return base(cwd)
}

func reduceFile(mode, file, cwd string) string {
	if file == "" || mode == "full" {
		return file
	}
	if mode == "relative" {
		abs := file
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, abs)
		}
		if r, ok := findRepo(cwd); ok {
			if rel, ok := within(r.root, abs); ok {
				return rel
			}
		}
	}
	return base(file)
}

// metadata builds the fields every event of this input carries.
func metadata(a Adapter, s *settings, in Input, slug string) map[string]any {
	cwd := in.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	tool := in.Tool
	if tool == "" {
		tool = in.Event
	}
	m := map[string]any{
		"source":  a.Source(),
		"trigger": slug,
		"tool":    cut(tool, 100),
		"session": cut(in.Session, 100),
		"domain":  cut(domain(cwd, s.rules), 100),
	}
	if s.privacy.host {
		host, _ := os.Hostname()
		m["host"] = host
	}
	if s.privacy.user {
		user := os.Getenv("USER")
		if user == "" {
			user = os.Getenv("USERNAME")
		}
		if user == "" {
			user = "unknown"
		}
		m["user"] = user
	}
	if s.privacy.cwd != "none" {
		m["cwd"] = cut(reduceCWD(s.privacy.cwd, cwd), 200)
	}
	if s.privacy.file != "none" {
		file := in.Program
		if file == "" {
			file = reduceFile(s.privacy.file, in.File, cwd)
		}
		m["file"] = cut(file, 200)
	}
	for key, v := range map[string]string{
		"session_source": cut(in.SessionSource, 50),
		"reason":         cut(in.Reason, 50),
		"agent_type":     cut(in.AgentType, 100),
		"skill":          cut(in.Skill, 100),
		"label":          cut(in.Label, 100),
	} {
		if v != "" {
			m[key] = v
		}
	}
	return m
}

// addContext adds what turn and subagent ends carry besides the usage.
func addContext(m map[string]any, cwd string) {
	m["session_label"] = cut(os.Getenv("OSTRAKON_SESSION_LABEL"), 100)
	m["ticket"] = cut(ticket(cwd), 50)
}
