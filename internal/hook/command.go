package hook

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

// A shell command is reduced to the name of its program. When the command is
// not understood for sure, the answer is "": an empty name is better than a
// piece of an argument.

var (
	programRe    = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)
	assignmentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\[[^\]]*\])?\+?=`)
)

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}

const (
	maxProgram   = 100
	maxShellNest = 2
)

// programName takes the command of a tool input, a string or an argv array.
func programName(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return fromLine(s, 0)
	}
	var argv []string
	if json.Unmarshal(raw, &argv) == nil {
		return fromArgv(argv, 0)
	}
	return ""
}

func fromArgv(argv []string, depth int) string {
	i := 0
	for i < len(argv) && assignmentRe.MatchString(argv[i]) {
		i++
	}
	if i == len(argv) {
		return ""
	}
	name := baseName(argv[i])
	if shells[name] && depth < maxShellNest {
		if script, ok := shellScript(argv[i+1:]); ok {
			if inner := fromLine(script, depth+1); inner != "" {
				return inner
			}
		}
	}
	return name
}

// shellScript returns the script of a `-c` or `-lc` shell invocation.
func shellScript(args []string) (string, bool) {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			return "", false // a script file: the shell is the program
		}
		if !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
	}
	return "", false
}

func baseName(word string) string {
	name := path.Base(word)
	if name == "." || name == ".." || len(name) > maxProgram || !programRe.MatchString(name) {
		return ""
	}
	return name
}

type shellWord struct {
	value string
	plain bool // written without any quote or backslash
	// opaque: holds a substitution or a construct the lexer does not follow,
	// so where the word ends is unknown.
	opaque bool
	end    byte // the operator or blank that ended the word, 0 at the end
}

// nextWord reads one word of a shell line starting at i.
func nextWord(s string, i int) (shellWord, int) {
	w := shellWord{plain: true}
	var b strings.Builder
	for i < len(s) {
		c := s[i]
		switch c {
		case ' ', '\t', '\r', '\n', ';', '&', '|', '<', '>', '(', ')':
			w.value, w.end = b.String(), c
			return w, i
		case '\\':
			w.plain = false
			if i+1 < len(s) && s[i+1] != '\n' {
				b.WriteByte(s[i+1])
			}
			i += 2
			continue
		case '\'':
			w.plain = false
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				w.opaque = true
				return w, len(s)
			}
			b.WriteString(s[i+1 : i+1+j])
			i += j + 2
			continue
		case '"':
			w.plain = false
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '`' || (s[i] == '$' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{')) {
					w.opaque = true
				}
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\"\\$`\n", s[i+1]) >= 0 {
					i++
					if s[i] == '\n' {
						i++
						continue
					}
				}
				b.WriteByte(s[i])
				i++
			}
			if i >= len(s) {
				w.opaque = true
				return w, len(s)
			}
			i++
			continue
		case '`':
			w.opaque = true
		case '$':
			if i+1 < len(s) && strings.IndexByte("({'\"", s[i+1]) >= 0 {
				w.opaque = true
			}
		}
		b.WriteByte(c)
		i++
	}
	w.value = b.String()
	return w, len(s)
}

// isFileDescriptor reports whether a word is the number before a redirection.
func isFileDescriptor(w shellWord) bool {
	return w.plain && (w.end == '<' || w.end == '>') && w.value != "" && strings.Trim(w.value, "0123456789") == ""
}

func isRedirect(s string, i int) bool {
	return s[i] == '<' || s[i] == '>' || (s[i] == '&' && i+1 < len(s) && s[i+1] == '>')
}

// redirections are the operators followed by one word, longest first.
var redirections = []string{"&>>", "&>", ">>", ">&", ">|", "<&", "<>", ">", "<"}

// skipRedirect returns the position after the redirection at i and its target,
// ok false when where it ends is not sure.
func skipRedirect(s string, i int) (int, bool) {
	if strings.HasPrefix(s[i:], "<<") {
		return 0, false // a here-document: the next lines are its text
	}
	for _, op := range redirections {
		if strings.HasPrefix(s[i:], op) {
			i += len(op)
			break
		}
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	target, next := nextWord(s, i)
	// "!" is the zsh form of ">|": the target is the word after it.
	if target.opaque || next == i || target.value == "!" {
		return 0, false
	}
	return next, true
}

func fromLine(line string, depth int) string {
	line = strings.ReplaceAll(line, "\\\n", "")
	var argv []string
	i := 0
	for i < len(line) {
		if isRedirect(line, i) {
			next, ok := skipRedirect(line, i)
			if !ok {
				return ""
			}
			i = next
			continue
		}
		switch line[i] {
		case ' ', '\t', '\r', '\n', ';', '&':
			i++
			continue
		}
		w, next := nextWord(line, i)
		if w.opaque || next == i {
			return "" // a subshell or a substitution first
		}
		i = next
		if isFileDescriptor(w) {
			continue // the redirection is read next
		}
		if assignmentRe.MatchString(w.value) {
			if w.end == '(' {
				return "" // array assignment
			}
			continue
		}
		if !w.plain {
			return ""
		}
		name := baseName(w.value)
		if !shells[name] || depth >= maxShellNest {
			return name
		}
		// Read the shell's arguments to find its script.
		for i < len(line) {
			if line[i] == ' ' || line[i] == '\t' {
				i++
				continue
			}
			arg, n := nextWord(line, i)
			if n == i || isFileDescriptor(arg) {
				break // an operator ends the command
			}
			i = n
			argv = append(argv, arg.value)
		}
		if script, ok := shellScript(argv); ok {
			if inner := fromLine(script, depth+1); inner != "" {
				return inner
			}
		}
		return name
	}
	return ""
}
