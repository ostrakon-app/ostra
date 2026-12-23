package hook

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	checkConnect = 2 * time.Second
	// minProbe is the least time worth a request: with less, a failure would say
	// nothing about the API.
	minProbe = 500 * time.Millisecond
	docsHint = `See "Hooks for coding agents" in the ostra documentation.`
)

// causeText words a refusal; reason is that of a 403 on send, when known.
func causeText(code int, sending bool, reason string) string {
	switch {
	case code >= 300 && code < 400:
		return fmt.Sprintf("the API URL redirects (HTTP %d): use the final https:// URL", code)
	case code == 401:
		return "the API key is rejected (401)"
	case code == 403 && sending && reason == refusedScope:
		return "the API key lacks the trigger:hit scope (403 on send): events are dropped"
	case code == 403 && sending && reason == refusedOwner:
		return "a trigger of the hook belongs to another account and you do not have the hit permission " +
			"on it (403 on send): its events are dropped, ask its owner for the permission or to delete the trigger"
	case code == 403 && sending:
		return "the API refuses events (403 on send): they are dropped, check that the key has the " +
			"trigger:hit scope and that you may send to the triggers of the hook"
	case code == 403:
		return "the API key lacks the trigger:read scope (403)"
	}
	return fmt.Sprintf("the API answers HTTP %d: check the API URL", code)
}

// keyRefused reports whether a status says the key itself does not do.
func keyRefused(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden
}

// check returns the configuration warning of a session start, "" when all is
// well or when this session was already warned. Its API probe ends by deadline,
// and is left to a later session when there is too little time for it.
func (r *Runner) check(a Adapter, s *settings, sid string, deadline time.Time) string {
	marker := ""
	if sid != "" {
		marker = filepath.Join(cacheDir(), "warned", a.Name()+"-"+safeName(sid))
		if _, err := os.Stat(marker); err == nil {
			return ""
		}
	}
	problems := s.problems

	if s.ready() {
		st := newStore(a.Name(), s.endpoint)
		probed := ""
		// A complete and fresh cache proves the setup works: no request then.
		if left := time.Until(deadline); left >= minProbe && !st.read().completeAndFresh(a.Slugs()) {
			res, err := s.newClient(r.UserAgent, left, min(left, checkConnect)).Get("/triggers", map[string]string{"limit": "1"}, nil)
			switch {
			case err != nil:
				probed = "the API is unreachable: check the API URL and the network"
			case !res.OK():
				probed = causeText(res.StatusCode, false, "")
				s.setupHelps = s.setupHelps || keyRefused(res.StatusCode)
			}
			if probed != "" {
				problems = append(problems, probed)
			}
		}
		if reason, err := os.ReadFile(st.createFile()); err == nil {
			_ = os.Remove(st.createFile())
			// Nothing to report once every trigger exists.
			switch {
			case st.read().complete(a.Slugs()):
			case string(reason) == limitReached:
				// Not setupHelps: the hook creates them once the plan allows it.
				problems = append(problems, "the trigger limit of your plan is reached (403 on create): "+
					"the missing triggers are not created and their events are dropped until you delete "+
					"unused triggers or change plan")
			default:
				s.setupHelps = true
				problems = append(problems, "the API key lacks the trigger:create scope (403 on create): "+
					"the missing triggers are not created and their events are dropped")
			}
		}
		if data, err := os.ReadFile(st.failFile()); err == nil {
			var f failure
			_ = os.Remove(st.failFile())
			if json.Unmarshal(data, &f) == nil && f.Code != 0 {
				if text := causeText(f.Code, true, f.Reason); text != probed {
					problems = append(problems, text)
					// No key sends to the trigger of another account.
					s.setupHelps = s.setupHelps || keyRefused(f.Code) && f.Reason != refusedOwner
				}
			}
		}
	}

	if len(problems) == 0 {
		return ""
	}
	if marker != "" {
		_ = writeFile(marker, nil)
	}
	msg := "Ostrakon: " + strings.Join(problems, "; ") + ". "
	if !s.ready() {
		msg += "Telemetry is off. "
	}
	if s.setupHelps && !s.disabled {
		msg += "Run `ostra hook setup " + a.Name() + "`. "
	}
	return msg + docsHint
}
