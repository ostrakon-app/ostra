package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/ssologin"
)

const oneProvider = `[{"id":"keycloak","name":"Keycloak","start_url":"x"}]`
const twoProviders = `[{"id":"keycloak","name":"Keycloak","start_url":"x"},{"id":"github","name":"GitHub","start_url":"y"}]`

type ssoServer struct {
	*httptest.Server
	mu        sync.Mutex
	providers string
	provCode  int
	tokenBody map[string]string
	tokenCode int
	tokenResp string
	uas       []string
	deviceSeq []string // answers of /auth/device/token, last one repeats
	deviceN   int
	codeCode  int
	codeResp  string
}

func newSSOServer(t *testing.T) *ssoServer {
	t.Helper()
	s := &ssoServer{providers: oneProvider, provCode: 200, tokenCode: 200,
		tokenResp: `{"access_token":"jwt_sso","refresh_token":"ref_sso","expires_in":900}`,
		codeCode:  200,
		codeResp:  `{"device_code":"DEV","user_code":"WDJB-MJHT","verification_uri":"https://web.example/#/device","interval":5,"expires_in":600}`,
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.uas = append(s.uas, r.UserAgent())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/oidc/providers":
			w.WriteHeader(s.provCode)
			_, _ = w.Write([]byte(s.providers))
		case "/auth/cli/token":
			_ = json.NewDecoder(r.Body).Decode(&s.tokenBody)
			w.WriteHeader(s.tokenCode)
			_, _ = w.Write([]byte(s.tokenResp))
		case "/auth/device/code":
			w.WriteHeader(s.codeCode)
			_, _ = w.Write([]byte(s.codeResp))
		case "/auth/device/token":
			var b map[string]string
			_ = json.NewDecoder(r.Body).Decode(&b)
			assert.Equal(t, "DEV", b["device_code"])
			a := s.deviceSeq[min(s.deviceN, len(s.deviceSeq)-1)]
			s.deviceN++
			if n, err := strconv.Atoi(a); err == nil {
				w.WriteHeader(n)
				_, _ = w.Write([]byte(`{"error":"x"}`))
				return
			}
			if a == "ok" {
				_, _ = w.Write([]byte(`{"access_token":"jwt_dev","refresh_token":"ref_dev","expires_in":900}`))
				return
			}
			w.WriteHeader(400)
			_, _ = fmt.Fprintf(w, `{"error":%q}`, a)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	t.Setenv("OSTRA_ENDPOINT", s.URL)
	return s
}

func execLogin(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	rootCmd.SetArgs(append([]string{"login"}, args...))
	stderr = captureStderr(t, func() {
		stdout = captureStdout(t, func() { err = rootCmd.Execute() })
	})
	return
}

func exitCode(t *testing.T, err error) (int, string) {
	t.Helper()
	var ee *exitError
	require.True(t, errors.As(err, &ee), "want an exitError, got %v", err)
	return ee.code, ee.errCode
}

// fakeBrowser follows the start URL like a browser that finished the login:
// it calls the loopback with the given query (state filled in).
func fakeBrowser(t *testing.T, startURLs *[]string, callback func(state string) string) {
	openBrowserFn = func(u string) error {
		*startURLs = append(*startURLs, u)
		parsed, err := url.Parse(u)
		require.NoError(t, err)
		q := parsed.Query()
		go func() {
			resp, err := http.Get(q.Get("redirect_uri") + callback(q.Get("state")))
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
}

func TestLoginSSO_Loopback(t *testing.T) {
	resetAuthFlags(t)
	srv := newSSOServer(t)

	var started []string
	fakeBrowser(t, &started, func(state string) string { return "?code=CODE1&state=" + state })

	stdout, stderr, err := execLogin(t, "--sso")
	require.NoError(t, err)
	assert.Contains(t, stdout, "Logged in successfully.")
	assert.Contains(t, stderr, "Open this URL")
	require.Len(t, started, 1)
	assert.Contains(t, stderr, started[0], "the URL is always printed")
	assert.NotContains(t, stdout+stderr, "CODE1", "the code is never printed")

	u, err := url.Parse(started[0])
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/auth/oidc/keycloak/cli/start", u.Scheme+"://"+u.Host+u.Path)
	q := u.Query()
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.Regexp(t, `^http://(127\.0\.0\.1|\[::1\]):[0-9]+/$`, q.Get("redirect_uri"))

	assert.Equal(t, "CODE1", srv.tokenBody["code"])
	assert.Equal(t, q.Get("redirect_uri"), srv.tokenBody["redirect_uri"])
	assert.Equal(t, ssologin.Challenge(srv.tokenBody["code_verifier"]), q.Get("code_challenge"), "PKCE verifier matches the challenge")

	tokens, err := client.NewTokenStore(client.DefaultTokenPath()).Load()
	require.NoError(t, err)
	require.NotNil(t, tokens)
	assert.Equal(t, "jwt_sso", tokens.AccessToken)
	assert.Equal(t, "ref_sso", tokens.RefreshToken)
}

func TestLoginSSO_UserAgentOnEveryRequest(t *testing.T) {
	resetAuthFlags(t)
	srv := newSSOServer(t)
	var started []string
	fakeBrowser(t, &started, func(state string) string { return "?code=C&state=" + state })

	_, _, err := execLogin(t, "--sso")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(srv.uas), 2)
	for _, ua := range srv.uas {
		assert.Regexp(t, `^ostra/\S+ \(`+runtime.GOOS+`; `+runtime.GOARCH+`\)$`, ua)
	}
}

func TestLoginSSO_NoBrowser(t *testing.T) {
	resetAuthFlags(t)
	newSSOServer(t)
	called := false
	openBrowserFn = func(string) error { called = true; return nil }
	ssoCallbackWait = 50 * time.Millisecond

	_, stderr, err := execLogin(t, "--sso", "--no-browser")
	code, errCode := exitCode(t, err)
	assert.Equal(t, client.ExitTimeout, code)
	assert.Equal(t, "timeout", errCode)
	assert.False(t, called)
	assert.Contains(t, stderr, "/auth/oidc/keycloak/cli/start?")
}

func TestLoginSSO_BrowserFailureStillPrintsURL(t *testing.T) {
	resetAuthFlags(t)
	newSSOServer(t)
	openBrowserFn = func(string) error { return errors.New("no xdg-open") }
	ssoCallbackWait = 50 * time.Millisecond

	_, stderr, err := execLogin(t, "--sso")
	require.Error(t, err)
	assert.Contains(t, stderr, "Could not open a browser")
	assert.Contains(t, stderr, "/cli/start?")
}

func TestLoginSSO_Cancelled(t *testing.T) {
	resetAuthFlags(t)
	srv := newSSOServer(t)
	var started []string
	fakeBrowser(t, &started, func(state string) string { return "?error=access_denied&state=" + state })

	_, _, err := execLogin(t, "--sso")
	code, errCode := exitCode(t, err)
	assert.Equal(t, 3, code)
	assert.Equal(t, "access_denied", errCode)
	assert.Nil(t, srv.tokenBody, "no token request after a cancel")
	tokens, _ := client.NewTokenStore(client.DefaultTokenPath()).Load()
	assert.Nil(t, tokens)
}

func TestLoginSSO_InvalidGrant(t *testing.T) {
	resetAuthFlags(t)
	srv := newSSOServer(t)
	srv.tokenCode, srv.tokenResp = 400, `{"error":"invalid_grant"}`
	var started []string
	fakeBrowser(t, &started, func(state string) string { return "?code=C&state=" + state })

	_, _, err := execLogin(t, "--sso")
	code, errCode := exitCode(t, err)
	assert.Equal(t, 1, code)
	assert.Equal(t, "invalid_grant", errCode)
}

func TestLoginSSO_ProviderPick(t *testing.T) {
	t.Run("several without --provider, not interactive", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.providers = twoProviders
		stdin = strings.NewReader("")
		isTerminalFn = func(int) bool { return false }
		_, _, err := execLogin(t, "--sso")
		code, errCode := exitCode(t, err)
		assert.Equal(t, 1, code)
		assert.Equal(t, "provider_required", errCode)
		assert.Contains(t, err.Error(), "keycloak, github")
	})

	t.Run("several with --provider", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.providers = twoProviders
		var started []string
		fakeBrowser(t, &started, func(state string) string { return "?code=C&state=" + state })
		_, _, err := execLogin(t, "--sso", "--provider", "github")
		require.NoError(t, err)
		assert.Contains(t, started[0], "/auth/oidc/github/cli/start?")
	})

	t.Run("several, interactive prompt", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.providers = twoProviders
		stdin = strings.NewReader("2\n")
		isTerminalFn = func(int) bool { return true }
		var started []string
		fakeBrowser(t, &started, func(state string) string { return "?code=C&state=" + state })
		_, stderr, err := execLogin(t, "--sso")
		require.NoError(t, err)
		assert.Contains(t, stderr, "1) Keycloak (keycloak)")
		assert.Contains(t, started[0], "/auth/oidc/github/cli/start?")
	})

	t.Run("unknown --provider", func(t *testing.T) {
		resetAuthFlags(t)
		newSSOServer(t)
		_, _, err := execLogin(t, "--sso", "--provider", "nope")
		_, errCode := exitCode(t, err)
		assert.Equal(t, "unknown_provider", errCode)
	})

	t.Run("no provider", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.providers = `[]`
		_, _, err := execLogin(t, "--sso")
		_, errCode := exitCode(t, err)
		assert.Equal(t, "no_provider", errCode)
	})
}

func TestLoginSSO_APITooOld(t *testing.T) {
	t.Run("providers 404", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.provCode, srv.providers = 404, "404 page not found"
		_, _, err := execLogin(t, "--sso")
		_, errCode := exitCode(t, err)
		assert.Equal(t, "api_too_old", errCode)
		assert.Contains(t, err.Error(), "update the Ostrakon API to v0.11.0")
	})

	t.Run("cli token 404", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.tokenCode, srv.tokenResp = 404, "404 page not found"
		var started []string
		fakeBrowser(t, &started, func(state string) string { return "?code=C&state=" + state })
		_, _, err := execLogin(t, "--sso")
		_, errCode := exitCode(t, err)
		assert.Equal(t, "api_too_old", errCode)
	})

	t.Run("device code 404", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.codeCode, srv.codeResp = 404, "404 page not found"
		_, _, err := execLogin(t, "--sso", "--device", "--no-browser")
		_, errCode := exitCode(t, err)
		assert.Equal(t, "api_too_old", errCode)
	})

	t.Run("device flow disabled is not too old", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.codeCode, srv.codeResp = 404, `{"error":"device_flow_disabled"}`
		_, _, err := execLogin(t, "--sso", "--device", "--no-browser")
		code, errCode := exitCode(t, err)
		assert.Equal(t, 4, code)
		assert.Equal(t, "device_flow_disabled", errCode)
	})
}

func TestLoginSSO_Device(t *testing.T) {
	var slept []time.Duration
	setup := func(t *testing.T, seq ...string) *ssoServer {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.deviceSeq = seq
		slept = nil
		ssoPollSleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
		return srv
	}

	t.Run("pending, slow_down, success", func(t *testing.T) {
		srv := setup(t, "authorization_pending", "slow_down", "authorization_pending", "ok")
		var opened []string
		openBrowserFn = func(u string) error { opened = append(opened, u); return nil }

		stdout, stderr, err := execLogin(t, "--sso", "--device")
		require.NoError(t, err)
		assert.Contains(t, stdout, "Logged in successfully.")
		assert.Contains(t, stderr, "https://web.example/#/device")
		assert.Contains(t, stderr, "WDJB-MJHT")
		assert.NotContains(t, stderr, "device_code")
		assert.Equal(t, []string{"https://web.example/#/device"}, opened, "the opened URL carries no code")
		s := 5 * time.Second
		assert.Equal(t, []time.Duration{s, s, 2 * s, 2 * s}, slept)
		assert.Equal(t, 4, srv.deviceN)

		tokens, err := client.NewTokenStore(client.DefaultTokenPath()).Load()
		require.NoError(t, err)
		assert.Equal(t, "jwt_dev", tokens.AccessToken)
		assert.Equal(t, "ref_dev", tokens.RefreshToken)
		for _, ua := range srv.uas {
			assert.True(t, strings.HasPrefix(ua, "ostra/"), ua)
		}
	})

	t.Run("denied", func(t *testing.T) {
		setup(t, "authorization_pending", "access_denied")
		_, _, err := execLogin(t, "--sso", "--device", "--no-browser")
		code, errCode := exitCode(t, err)
		assert.Equal(t, 3, code)
		assert.Equal(t, "access_denied", errCode)
		tokens, _ := client.NewTokenStore(client.DefaultTokenPath()).Load()
		assert.Nil(t, tokens)
	})

	t.Run("expired", func(t *testing.T) {
		setup(t, "expired_token")
		_, _, err := execLogin(t, "--sso", "--device", "--no-browser")
		code, errCode := exitCode(t, err)
		assert.Equal(t, 1, code)
		assert.Equal(t, "expired_token", errCode)
	})
}

func TestLoginSSO_FlagErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"device alone":      {"--device"},
		"provider alone":    {"--provider", "x"},
		"no-browser alone":  {"--no-browser"},
		"sso + identifier":  {"--sso", "--identifier", "a"},
		"sso + password":    {"--sso", "--password-stdin"},
		"device + provider": {"--sso", "--device", "--provider", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			resetAuthFlags(t)
			t.Setenv("OSTRA_ENDPOINT", "http://127.0.0.1:1")
			_, _, err := execLogin(t, args...)
			require.Error(t, err)
		})
	}
}

func TestLoginSSO_QuietKeepsTheInteraction(t *testing.T) {
	t.Run("loopback URL", func(t *testing.T) {
		resetAuthFlags(t)
		newSSOServer(t)
		openBrowserFn = func(string) error { return nil }
		ssoCallbackWait = 50 * time.Millisecond
		_, stderr, _ := execLogin(t, "-q", "--sso")
		assert.Contains(t, stderr, "/auth/oidc/keycloak/cli/start?")
		assert.NotContains(t, stderr, "Waiting for")
	})

	t.Run("device page and code", func(t *testing.T) {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.deviceSeq = []string{"ok"}
		ssoPollSleep = func(context.Context, time.Duration) error { return nil }
		stdout, stderr, err := execLogin(t, "-q", "--sso", "--device", "--no-browser")
		require.NoError(t, err)
		assert.Contains(t, stderr, "https://web.example/#/device")
		assert.Contains(t, stderr, "WDJB-MJHT")
		assert.NotContains(t, stderr, "Waiting for")
		assert.Empty(t, stdout)
	})
}

func TestLoginSSO_DevicePollErrors(t *testing.T) {
	setup := func(t *testing.T, seq ...string) *ssoServer {
		resetAuthFlags(t)
		srv := newSSOServer(t)
		srv.deviceSeq = seq
		ssoPollSleep = func(context.Context, time.Duration) error { return nil }
		return srv
	}

	for name, tc := range map[string]struct {
		status  string
		errCode string
		code    int
	}{
		"404 is api too old, at once": {"404", "api_too_old", 1},
		"401 is fatal":                {"401", "x", 2},
		"403 is fatal":                {"403", "x", 3},
	} {
		t.Run(name, func(t *testing.T) {
			srv := setup(t, tc.status)
			_, _, err := execLogin(t, "--sso", "--device", "--no-browser")
			code, errCode := exitCode(t, err)
			assert.Equal(t, tc.code, code)
			assert.Equal(t, tc.errCode, errCode)
			assert.Equal(t, 1, srv.deviceN, "no retry")
		})
	}

	t.Run("5xx is retried then succeeds", func(t *testing.T) {
		srv := setup(t, "500", "502", "ok")
		_, _, err := execLogin(t, "--sso", "--device", "--no-browser")
		require.NoError(t, err)
		assert.Equal(t, 3, srv.deviceN)
	})

	t.Run("5xx three times gives up", func(t *testing.T) {
		srv := setup(t, "503")
		_, _, err := execLogin(t, "--sso", "--device", "--no-browser")
		require.Error(t, err)
		assert.Equal(t, 3, srv.deviceN)
	})
}

func TestCancelledErr(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	boom := errors.New("boom")
	assert.Equal(t, boom, cancelledErr(ctx, boom))
	cancel()
	code, errCode := exitCode(t, cancelledErr(ctx, boom))
	assert.Equal(t, 1, code)
	assert.Equal(t, "cancelled", errCode)
}

func TestClean(t *testing.T) {
	assert.Equal(t, "[31mred[0m", clean("\x1b[31mred\x1b[0m"))
	assert.Equal(t, "ab", clean("a\x00\r\n\tb\x7f"))
	assert.Equal(t, "WDJB-MJHT é", clean("WDJB-MJHT é"))
}

func TestLoginSSO_ServerStringsAreCleaned(t *testing.T) {
	resetAuthFlags(t)
	srv := newSSOServer(t)
	srv.deviceSeq = []string{"ok"}
	srv.codeResp = `{"device_code":"DEV","user_code":"AB\u001b[2JCD","verification_uri":"https://web.example/\u001b]0;pwn\u0007x","interval":5,"expires_in":600}`
	ssoPollSleep = func(context.Context, time.Duration) error { return nil }
	_, stderr, err := execLogin(t, "--sso", "--device", "--no-browser")
	require.NoError(t, err)
	assert.NotContains(t, stderr, "\x1b")
	assert.NotContains(t, stderr, "\x07")

	resetAuthFlags(t)
	srv = newSSOServer(t)
	srv.provCode, srv.providers = 500, `{"error":"bad\u001b[2J","message":"m\u001b[0m"}`
	_, _, err = execLogin(t, "--sso")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "\x1b")
	_, errCode := exitCode(t, err)
	assert.NotContains(t, errCode, "\x1b")
}
