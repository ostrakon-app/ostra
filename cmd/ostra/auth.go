package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostrakon/api/internal/adapter/api/dto"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/output"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Authentication management",
}

var registerCmd = &cobra.Command{
	Use:   "register",
	Short: "Create a new account",
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp dto.RegisterResponse
		httpResp, err := apiClient.Post("/auth/register", nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 201 {
			return handleAPIError(httpResp)
		}

		if flagQuiet {
			fmt.Println(resp.OSP)
			return nil
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, false)
			return f.WriteObject(resp)
		default:
			fmt.Printf("Account ID: %s\n", resp.AccountID)
			fmt.Printf("OSP:        %s\n", resp.OSP)
			fmt.Println()
			fmt.Println("Save your OSP — it's your only way to log in.")
			return nil
		}
	},
}

var loginOSP string

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate with your OSP",
	RunE: func(cmd *cobra.Command, args []string) error {
		osp := loginOSP
		if osp == "" {
			fmt.Print("OSP: ")
			fmt.Scanln(&osp)
		}
		if osp == "" {
			return fmt.Errorf("OSP is required")
		}

		body := dto.LoginRequest{OSP: osp}
		var resp dto.LoginResponse
		httpResp, err := apiClient.Post("/auth/login", body, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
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

			httpResp, err := apiClient.Post("/auth/logout-all", nil, nil)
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
		var resp dto.AccountResponse
		httpResp, err := apiClient.Get("/auth/me", nil, &resp)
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
			return f.WriteObject(map[string]interface{}{
				"account_id": resp.ID,
				"plan":       resp.Plan,
				"method":     method,
				"source":     source,
				"limits":     resp.Limits,
				"expires_at": expiryJSON,
			})
		default:
			expiryText := "n/a"
			if !expiry.IsZero() {
				expiryText = expiry.Format("2006-01-02 15:04")
			}

			fmt.Printf("Account:  %s\n", resp.ID)
			fmt.Printf("Plan:     %s\n", resp.Plan)
			if source != "" {
				fmt.Printf("Method:   %s (%s)\n", method, source)
			} else {
				fmt.Printf("Method:   %s\n", method)
			}
			fmt.Printf("Expiry:   %s\n", expiryText)
			fmt.Printf("Limits:   %d RPM, %d max triggers, retention %s\n",
				resp.Limits.RPM, resp.Limits.MaxTriggers, resp.Limits.Retention)
			return nil
		}
	},
}

var authRotateCmd = &cobra.Command{
	Use:   "rotate",
	Short: "Rotate your OSP (JWT-only)",
	Annotations: map[string]string{
		authRequirementKey: authRequirementJWT,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp dto.RotateResponse
		httpResp, err := apiClient.Post("/auth/rotate", nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if flagQuiet {
			fmt.Println(resp.OSP)
			return nil
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, false)
			return f.WriteObject(resp)
		default:
			fmt.Printf("New OSP: %s\n", resp.OSP)
			fmt.Println("Refresh tokens revoked, old OSP no longer valid. Access tokens already issued stay valid until they expire (15 minutes max). Save your new OSP.")
			return nil
		}
	},
}

func init() {
	loginCmd.Flags().StringVar(&loginOSP, "osp", "", "One-shot password")
	logoutCmd.Flags().BoolVar(&logoutAll, "all", false, "Invalidate all sessions server-side")

	authCmd.AddCommand(authStatusCmd, authRotateCmd)
	rootCmd.AddCommand(registerCmd, loginCmd, logoutCmd, authCmd)
}

// handleAPIError parses an error response and returns an error carrying the
// mapped exit code.
func handleAPIError(resp *client.Response) error {
	var apiErr dto.ErrorResponse
	if err := client.UnmarshalBody(resp.Body, &apiErr); err != nil {
		return fmt.Errorf("API error (HTTP %d)", resp.StatusCode)
	}

	return newExitError(client.MapExitCode(resp.StatusCode), apiErr.Error, apiErr.Message)
}
