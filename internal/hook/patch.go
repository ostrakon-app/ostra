package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// An apply_patch call is reduced to the path of the first file it names. A patch
// is file content: when it is not understood for sure, the answer is "".

const maxPatchPath = 4096

var patchHeaders = []string{"*** Add File: ", "*** Update File: ", "*** Delete File: "}

// patchedFile reads the header that opens the first hunk, the line after
// "*** Begin Patch", and nothing else: a later line that looks like a header may
// be content. A relative path is resolved against cwd.
func patchedFile(raw json.RawMessage, cwd string) string {
	var patch string
	if json.Unmarshal(raw, &patch) != nil || !strings.HasSuffix(strings.TrimRight(patch, "\r\n"), "\n*** End Patch") {
		return ""
	}
	begin, rest, _ := strings.Cut(patch, "\n")
	header, _, _ := strings.Cut(rest, "\n")
	if strings.TrimSuffix(begin, "\r") != "*** Begin Patch" {
		return ""
	}
	header = strings.TrimSuffix(header, "\r")
	for _, prefix := range patchHeaders {
		file, ok := strings.CutPrefix(header, prefix)
		if !ok {
			continue
		}
		if !plainPath(file) {
			return ""
		}
		if cwd != "" && !filepath.IsAbs(file) {
			file = filepath.Join(cwd, file)
		}
		return file
	}
	return ""
}

// plainPath reports whether s reads as the path of a file and nothing else.
func plainPath(s string) bool {
	if s == "" || len(s) > maxPatchPath || s != strings.TrimSpace(s) || strings.Contains(s, "*** ") {
		return false
	}
	// utf8.RuneError is what the JSON decoder makes of an invalid byte.
	if strings.ContainsFunc(s, func(r rune) bool {
		return r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}) {
		return false
	}
	last := s[strings.LastIndexAny(s, `/\`)+1:]
	return last != "" && last != "." && last != ".."
}
