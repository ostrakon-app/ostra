package main

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/output"
)

var (
	isTerminalFn   = term.IsTerminal
	readPasswordFn = term.ReadPassword
)

func stdinIsTTY() (int, bool) {
	if f, ok := stdin.(*os.File); ok {
		fd := int(f.Fd())
		return fd, isTerminalFn(fd)
	}
	return -1, isTerminalFn(-1)
}

func readLineRaw(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func promptLine(r *bufio.Reader, label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	line, err := readLineRaw(r)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func promptPassword(label string) (string, error) {
	fd, isTTY := stdinIsTTY()
	if !isTTY {
		return "", fmt.Errorf("cannot prompt for password on non-interactive stdin (use --password-stdin)")
	}
	fmt.Fprint(os.Stderr, label)
	b, err := readPasswordFn(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Authentication management",
}

var (
	registerUsername      string
	registerEmail         string
	registerPasswordStdin bool
)

var registerCmd = &cobra.Command{
	Use:   "register",
	Short: "Create a new account",
	RunE: func(cmd *cobra.Command, args []string) error {
		r := bufio.NewReader(stdin)

		username := strings.TrimSpace(registerUsername)
		email := strings.TrimSpace(registerEmail)
		if registerPasswordStdin {
			if username == "" || email == "" {
				return fmt.Errorf("--username and --email are required when using --password-stdin")
			}
		} else {
			var err error
			if username == "" {
				username, err = promptLine(r, "Username: ")
				if err != nil {
					return err
				}
			}
			if username == "" {
				return fmt.Errorf("username is required")
			}
			if email == "" {
				email, err = promptLine(r, "Email: ")
				if err != nil {
					return err
				}
			}
			if email == "" {
				return fmt.Errorf("email is required")
			}
		}

		var password string
		var err error
		if registerPasswordStdin {
			password, err = readLineRaw(r)
			if err != nil {
				return err
			}
		} else {
			password, err = promptPassword("Password: ")
			if err != nil {
				return err
			}
			if password == "" {
				return fmt.Errorf("password is required")
			}
			confirm, err := promptPassword("Confirm password: ")
			if err != nil {
				return err
			}
			if password != confirm {
				return fmt.Errorf("passwords do not match")
			}
		}
		if password == "" {
			return fmt.Errorf("password is required")
		}

		body := apiclient.DtoRegisterRequest{
			Username: username,
			Email:    email,
			Password: password,
		}
		var resp apiclient.DtoRegisterResponse
		httpResp, err := respond(&resp)(api.PostAuthRegister(bg, body))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 201 {
			return handleAPIError(httpResp)
		}

		tokens := &client.Tokens{
			AccessToken:  resp.AccessToken,
			RefreshToken: resp.RefreshToken,
			ExpiresIn:    resp.ExpiresIn,
		}
		if err := tokenStore.Save(tokens); err != nil {
			return fmt.Errorf("save tokens: %w", err)
		}

		if flagQuiet {
			fmt.Println(resp.AccountID)
			return nil
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, false)
			return f.WriteObject(resp)
		default:
			fmt.Printf("Account ID: %s\n", resp.AccountID)
			fmt.Printf("Username:   %s\n", resp.Username)
			fmt.Printf("Email:      %s\n", resp.Email)
			fmt.Println("Logged in successfully.")
			return nil
		}
	},
}

var (
	loginIdentifier    string
	loginPasswordStdin bool
)

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate with a password or, with --sso, through the identity provider",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := checkLoginSSOFlags(); err != nil {
			return err
		}
		if loginSSO {
			return runLoginSSO(cmd)
		}
		r := bufio.NewReader(stdin)

		identifier := strings.TrimSpace(loginIdentifier)
		if loginPasswordStdin {
			if identifier == "" {
				return fmt.Errorf("--identifier is required when using --password-stdin")
			}
		} else if identifier == "" {
			var err error
			identifier, err = promptLine(r, "Username or email: ")
			if err != nil {
				return err
			}
		}
		if identifier == "" {
			return fmt.Errorf("username or email is required")
		}

		var password string
		var err error
		if loginPasswordStdin {
			password, err = readLineRaw(r)
			if err != nil {
				return err
			}
		} else {
			password, err = promptPassword("Password: ")
			if err != nil {
				return err
			}
		}
		if password == "" {
			return fmt.Errorf("password is required")
		}

		body := apiclient.DtoLoginRequest{
			Identifier: identifier,
			Password:   password,
		}
		var resp apiclient.DtoLoginResponse
		httpResp, err := respond(&resp)(api.PostAuthLogin(bg, body))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if err := saveLoginTokens(resp); err != nil {
			return err
		}

		if !flagQuiet {
			fmt.Println("Logged in successfully.")
		}
		return nil
	},
}

var logoutAll bool

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Log out (remove local tokens or invalidate all sessions)",
	RunE: func(cmd *cobra.Command, args []string) error {
		if logoutAll {
			tokens, err := tokenStore.Load()
			if err != nil {
				return err
			}
			if tokens == nil {
				return fmt.Errorf("not logged in")
			}
			if apiClient.RequireJWT() != nil {
				return newExitError(client.MapExitCode(http.StatusForbidden), "forbidden", "logout --all needs a login session, run ostra login (an API key is in use)")
			}

			httpResp, err := respond(nil)(api.PostAuthLogoutAll(bg))
			if err != nil {
				return err
			}
			if httpResp.StatusCode != 200 {
				return handleAPIError(httpResp)
			}
		}

		if err := tokenStore.Clear(); err != nil {
			return err
		}

		if !flagQuiet {
			if logoutAll {
				fmt.Println("All sessions invalidated.")
			} else {
				fmt.Println("Logged out.")
			}
		}
		return nil
	},
}

var authStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show current auth status",
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp apiclient.DtoAccountResponse
		httpResp, err := respond(&resp)(api.GetAuthMe(bg))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		method, _ := authResolver.Resolve()

		var source string
		var expiry time.Time
		switch method {
		case "api-key":
			source = apiKeySource
		case "jwt":
			source = "login"
			if tokens, _ := tokenStore.Load(); tokens != nil {
				expiry = tokens.ExpiresAt()
			}
		}

		var expiryJSON interface{}
		if !expiry.IsZero() {
			expiryJSON = expiry.Format(time.RFC3339)
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			obj := map[string]interface{}{
				"account_id": resp.ID,
				"plan":       resp.Plan,
				"method":     method,
				"source":     source,
				"limits":     resp.Limits,
				"expires_at": expiryJSON,
			}
			if resp.Username != nil && *resp.Username != "" {
				obj["username"] = *resp.Username
			}
			if resp.Email != nil && *resp.Email != "" {
				obj["email"] = *resp.Email
			}
			return f.WriteObject(obj)
		default:
			expiryText := "n/a"
			if !expiry.IsZero() {
				expiryText = expiry.Format("2006-01-02 15:04")
			}

			fmt.Printf("Account:  %s\n", resp.ID)
			if resp.Username != nil && *resp.Username != "" {
				fmt.Printf("Username: %s\n", *resp.Username)
			}
			if resp.Email != nil && *resp.Email != "" {
				fmt.Printf("Email:    %s\n", *resp.Email)
			}
			fmt.Printf("Plan:     %s\n", resp.Plan)
			if source != "" {
				fmt.Printf("Method:   %s (%s)\n", method, source)
			} else {
				fmt.Printf("Method:   %s\n", method)
			}
			fmt.Printf("Expiry:   %s\n", expiryText)
			fmt.Printf("Limits:   %d RPM, %d max triggers, retention %s\n",
				resp.Limits.Rpm, resp.Limits.MaxTriggers, resp.Limits.Retention)
			return nil
		}
	},
}

var authPasswordStdin bool

var authPasswordCmd = &cobra.Command{
	Use:   "password",
	Short: "Change your password (JWT-only)",
	Annotations: map[string]string{
		authRequirementKey: authRequirementJWT,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var currentPassword, newPassword string
		var err error

		if authPasswordStdin {
			r := bufio.NewReader(stdin)
			currentPassword, err = readLineRaw(r)
			if err != nil {
				return err
			}
			newPassword, err = readLineRaw(r)
			if err != nil {
				return err
			}
		} else {
			currentPassword, err = promptPassword("Current password: ")
			if err != nil {
				return err
			}
			if currentPassword == "" {
				return fmt.Errorf("current password is required")
			}
			newPassword, err = promptPassword("New password: ")
			if err != nil {
				return err
			}
			if newPassword == "" {
				return fmt.Errorf("new password is required")
			}
			confirm, err := promptPassword("Confirm new password: ")
			if err != nil {
				return err
			}
			if newPassword != confirm {
				return fmt.Errorf("passwords do not match")
			}
		}
		if currentPassword == "" {
			return fmt.Errorf("current password is required")
		}
		if newPassword == "" {
			return fmt.Errorf("new password is required")
		}

		body := apiclient.DtoChangePasswordRequest{
			CurrentPassword: currentPassword,
			NewPassword:     newPassword,
		}
		var resp apiclient.DtoStatusResponse
		httpResp, err := respond(&resp)(api.PostAuthPassword(bg, body))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if flagQuiet {
			return nil
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, false)
			return f.WriteObject(resp)
		default:
			fmt.Println("Password updated. Other sessions have been signed out.")
			return nil
		}
	},
}

func init() {
	registerCmd.Flags().StringVar(&registerUsername, "username", "", "Account username")
	registerCmd.Flags().StringVar(&registerEmail, "email", "", "Account email address")
	registerCmd.Flags().BoolVar(&registerPasswordStdin, "password-stdin", false, "Read password from stdin")

	loginCmd.Flags().StringVar(&loginIdentifier, "identifier", "", "Username or email")
	loginCmd.Flags().BoolVar(&loginPasswordStdin, "password-stdin", false, "Read password from stdin")
	loginCmd.Flags().BoolVar(&loginSSO, "sso", false, "Log in through the single sign-on provider of the server (opens a browser)")
	loginCmd.Flags().StringVar(&loginProvider, "provider", "", "SSO provider id (with --sso, needed when the server has several)")
	loginCmd.Flags().BoolVar(&loginDevice, "device", false, "With --sso: approve the login from another device with a code (no local browser needed)")
	loginCmd.Flags().BoolVar(&loginNoBrowser, "no-browser", false, "With --sso: print the URL, do not try to open a browser")

	logoutCmd.Flags().BoolVar(&logoutAll, "all", false, "Invalidate all sessions server-side")

	authPasswordCmd.Flags().BoolVar(&authPasswordStdin, "password-stdin", false, "Read current and new passwords from stdin (two lines)")

	authCmd.AddCommand(authStatusCmd, authPasswordCmd)
	rootCmd.AddCommand(registerCmd, loginCmd, logoutCmd, authCmd)
}

// handleAPIError parses an error response and returns an error carrying the
// mapped exit code.
func handleAPIError(resp *client.Response) error {
	var apiErr apiclient.DtoErrorResponse
	if err := client.UnmarshalBody(resp.Body, &apiErr); err != nil {
		return fmt.Errorf("API error (HTTP %d)", resp.StatusCode)
	}

	return newExitError(client.MapExitCode(resp.StatusCode), clean(apiErr.Error), clean(deref(apiErr.Message)))
}
