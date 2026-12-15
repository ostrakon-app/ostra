package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/browser"
	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/ssologin"
)

var (
	loginSSO       bool
	loginProvider  string
	loginDevice    bool
	loginNoBrowser bool
)

// Seams for the tests: opening the browser, the polling clock and the wait.
var (
	openBrowserFn   = browser.Open
	ssoPollSleep    = ssologin.RealSleep
	ssoCallbackWait = ssologin.CallbackTimeout
)

// apiTooOldError is returned when an SSO endpoint does not exist on the API.
func apiTooOldError() error {
	return newExitError(1, "api_too_old", fmt.Sprintf(
		"this API does not support SSO login from the CLI: update the Ostrakon API to %s or newer", minAPIVersion))
}

// saveLoginTokens stores the session of a login the way the password login does.
func saveLoginTokens(resp apiclient.DtoLoginResponse) error {
	tokens := &client.Tokens{
		AccessToken:  resp.AccessToken,
		RefreshToken: deref(resp.RefreshToken),
		ExpiresIn:    int64(resp.ExpiresIn),
	}
	if err := tokenStore.Save(tokens); err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	return nil
}

func checkLoginSSOFlags() error {
	if !loginSSO {
		if loginDevice || loginProvider != "" || loginNoBrowser {
			return fmt.Errorf("--device, --provider and --no-browser need --sso")
		}
		return nil
	}
	if loginIdentifier != "" || loginPasswordStdin {
		return fmt.Errorf("--sso cannot be combined with --identifier or --password-stdin")
	}
	if loginDevice && loginProvider != "" {
		return fmt.Errorf("--provider is not used with --device: the provider is chosen in the web app")
	}
	return nil
}

func runLoginSSO(cmd *cobra.Command) error {
	ctx, stop := signal.NotifyContext(bg, os.Interrupt)
	defer stop()

	var resp apiclient.DtoLoginResponse
	var err error
	if loginDevice {
		resp, err = deviceLogin(ctx)
	} else {
		resp, err = loopbackLogin(ctx)
	}
	if err != nil {
		return err
	}
	if err := saveLoginTokens(resp); err != nil {
		return err
	}
	if !flagQuiet {
		fmt.Println("Logged in successfully.")
	}
	return nil
}

// show prints what the user must act on (the URL, the page, the code): always, -q included.
func show(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format, a...)
}

// clean drops control characters (ESC included) from a server-supplied string
// before it reaches the terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// cancelledErr maps a Ctrl-C during a request to the common cancelled exit.
func cancelledErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return newExitError(1, "cancelled", "login cancelled")
	}
	return err
}

func say(format string, a ...any) {
	if !flagQuiet {
		fmt.Fprintf(os.Stderr, format, a...)
	}
}

// pickProvider lists the SSO providers and returns the id to use.
func pickProvider(ctx context.Context) (string, error) {
	var providers []apiclient.DtoOIDCProviderResponse
	httpResp, err := respond(&providers)(api.GetAuthOidcProviders(ctx))
	if err != nil {
		return "", cancelledErr(ctx, err)
	}
	if httpResp.StatusCode == http.StatusNotFound {
		return "", apiTooOldError()
	}
	if httpResp.StatusCode != http.StatusOK {
		return "", handleAPIError(httpResp)
	}
	if len(providers) == 0 {
		return "", newExitError(1, "no_provider", "no SSO provider is configured on this server")
	}

	ids := make([]string, len(providers))
	for i, p := range providers {
		ids[i] = p.ID
	}
	if loginProvider != "" {
		for _, id := range ids {
			if id == loginProvider {
				return id, nil
			}
		}
		return "", newExitError(1, "unknown_provider", fmt.Sprintf("unknown provider %q, available: %s", clean(loginProvider), clean(strings.Join(ids, ", "))))
	}
	if len(providers) == 1 {
		return providers[0].ID, nil
	}

	if _, isTTY := stdinIsTTY(); !isTTY {
		return "", newExitError(1, "provider_required", "several SSO providers are available, pass --provider (one of: "+clean(strings.Join(ids, ", "))+")")
	}
	fmt.Fprintln(os.Stderr, "Several SSO providers are available:")
	for i, p := range providers {
		fmt.Fprintf(os.Stderr, "  %d) %s (%s)\n", i+1, clean(p.Name), clean(p.ID))
	}
	r := bufio.NewReader(stdin)
	line, err := promptLine(r, "Provider number: ")
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 1 || n > len(providers) {
		return "", newExitError(1, "invalid_choice", "invalid provider number")
	}
	return providers[n-1].ID, nil
}

// showBrowserURL prints the URL and, unless --no-browser, tries to open it.
func showBrowserURL(target string) {
	show("Open this URL in your browser to sign in:\n  %s\n", target)
	if loginNoBrowser {
		return
	}
	if err := openBrowserFn(target); err != nil {
		say("Could not open a browser (%v), open the URL above yourself.\n", err)
	}
}

func loopbackLogin(ctx context.Context) (apiclient.DtoLoginResponse, error) {
	var none apiclient.DtoLoginResponse

	provider, err := pickProvider(ctx)
	if err != nil {
		return none, err
	}
	verifier, err := ssologin.NewVerifier()
	if err != nil {
		return none, err
	}
	state, err := ssologin.NewState()
	if err != nil {
		return none, err
	}
	ln, redirectURI, err := ssologin.Listen()
	if err != nil {
		return none, err
	}

	q := url.Values{}
	q.Set("redirect_uri", redirectURI)
	q.Set("code_challenge", ssologin.Challenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	start := strings.TrimRight(cfg.Endpoint, "/") + "/auth/oidc/" + url.PathEscape(provider) + "/cli/start?" + q.Encode()

	showBrowserURL(start)
	say("Waiting for the login in the browser (Ctrl-C to cancel)...\n")

	code, err := ssologin.WaitCallback(ctx, ln, state, ssoCallbackWait)
	if err != nil {
		var ce *ssologin.CallbackError
		switch {
		case errors.As(err, &ce) && ce.Code == "access_denied":
			return none, newExitError(3, "access_denied", "the login was cancelled or refused")
		case errors.As(err, &ce):
			return none, newExitError(1, ce.Code, "the login failed: "+ce.Code)
		case errors.Is(err, ssologin.ErrTimeout):
			return none, newExitError(client.ExitTimeout, "timeout", "timed out waiting for the browser login, run ostra login --sso again")
		case errors.Is(err, context.Canceled):
			return none, newExitError(1, "cancelled", "login cancelled")
		}
		return none, err
	}

	var resp apiclient.DtoLoginResponse
	httpResp, err := respond(&resp)(api.PostAuthCliToken(ctx, apiclient.DtoCLITokenRequest{
		Code:         code,
		CodeVerifier: verifier,
		RedirectURI:  redirectURI,
	}))
	if err != nil {
		return none, cancelledErr(ctx, err)
	}
	switch httpResp.StatusCode {
	case http.StatusOK:
		return resp, nil
	case http.StatusNotFound:
		return none, apiTooOldError()
	default:
		return none, handleAPIError(httpResp)
	}
}

func deviceLogin(ctx context.Context) (apiclient.DtoLoginResponse, error) {
	var none apiclient.DtoLoginResponse

	var code apiclient.DtoDeviceCodeResponse
	httpResp, err := respond(&code)(api.PostAuthDeviceCode(ctx))
	if err != nil {
		return none, cancelledErr(ctx, err)
	}
	switch {
	case httpResp.StatusCode == http.StatusNotFound:
		var apiErr apiclient.DtoErrorResponse
		if client.UnmarshalBody(httpResp.Body, &apiErr) == nil && apiErr.Error == "device_flow_disabled" {
			return none, newExitError(4, "device_flow_disabled", "device login is not enabled on this server")
		}
		return none, apiTooOldError()
	case httpResp.StatusCode != http.StatusOK:
		return none, handleAPIError(httpResp)
	}

	show("To sign in, open this page and enter the code:\n  %s\n  code: %s\n", clean(code.VerificationURI), clean(code.UserCode))
	show("Only approve if you just ran ostra login yourself.\n")
	if !loginNoBrowser {
		if err := openBrowserFn(code.VerificationURI); err != nil {
			say("Could not open a browser (%v), open the page above yourself.\n", err)
		}
	}
	say("Waiting for approval (expires in %d min, Ctrl-C to cancel)...\n", (code.ExpiresIn+59)/60)

	var tokens apiclient.DtoLoginResponse
	poller := ssologin.Poller{
		Interval:  time.Duration(code.Interval) * time.Second,
		ExpiresIn: time.Duration(code.ExpiresIn) * time.Second,
		Sleep:     ssoPollSleep,
	}
	err = poller.Run(ctx, func(ctx context.Context) (bool, string, error) {
		r, err := respond(&tokens)(api.PostAuthDeviceToken(ctx, apiclient.DtoDeviceTokenRequest{DeviceCode: code.DeviceCode}))
		if err != nil {
			return false, "", err
		}
		switch r.StatusCode {
		case http.StatusOK:
			return true, "", nil
		case http.StatusTooManyRequests:
			return false, ssologin.SlowDown, nil
		case http.StatusBadRequest:
			var apiErr apiclient.DtoErrorResponse
			if err := client.UnmarshalBody(r.Body, &apiErr); err != nil {
				return false, "", ssologin.Fatal(fmt.Errorf("API error (HTTP %d)", r.StatusCode))
			}
			return false, clean(apiErr.Error), nil
		case http.StatusNotFound:
			return false, "", ssologin.Fatal(apiTooOldError())
		default:
			if r.StatusCode >= 500 {
				// transient: counts toward the retries
				return false, "", fmt.Errorf("API error (HTTP %d)", r.StatusCode)
			}
			return false, "", ssologin.Fatal(handleAPIError(r))
		}
	})
	switch {
	case err == nil:
		return tokens, nil
	case errors.Is(err, ssologin.ErrDenied):
		return none, newExitError(3, "access_denied", "the login request was denied")
	case errors.Is(err, ssologin.ErrExpired):
		return none, newExitError(1, "expired_token", "the login request expired, run ostra login --sso --device again")
	case errors.Is(err, context.Canceled):
		return none, newExitError(1, "cancelled", "login cancelled")
	}
	return none, err
}
