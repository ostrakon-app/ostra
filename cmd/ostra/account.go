package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/output"
)

var accountCmd = &cobra.Command{
	Use:   "account",
	Short: "Account information",
}

var accountMeCmd = &cobra.Command{
	Use:   "me",
	Short: "Show account info",
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp apiclient.DtoAccountResponse
		httpResp, err := respond(&resp)(api.GetAuthMe(bg))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			return f.WriteObject(resp)
		default:
			fmt.Printf("ID:           %s\n", resp.ID)
			if resp.Username != nil && *resp.Username != "" {
				fmt.Printf("Username:     %s\n", *resp.Username)
			}
			if resp.Email != nil && *resp.Email != "" {
				fmt.Printf("Email:        %s\n", *resp.Email)
			}
			if resp.DisplayName != nil {
				fmt.Printf("Name:         %s\n", *resp.DisplayName)
			}
			fmt.Printf("Plan:         %s\n", resp.Plan)
			fmt.Printf("RPM:          %d\n", resp.Limits.Rpm)
			fmt.Printf("Max Triggers: %d\n", resp.Limits.MaxTriggers)
			fmt.Printf("Retention:    %s\n", resp.Limits.Retention)
			fmt.Printf("Created:      %s\n", resp.CreatedAt.Format("2006-01-02"))
			return nil
		}
	},
}

var accountUsageCmd = &cobra.Command{
	Use:   "usage",
	Short: "Show account usage statistics",
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp apiclient.DtoUsageResponse
		httpResp, err := respond(&resp)(api.GetAccountUsage(bg))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			return f.WriteObject(resp)
		case "csv":
			f := output.NewCSVFormatter(os.Stdout)
			rows := [][]string{{
				resp.Period,
				fmt.Sprintf("%d", resp.Triggers.Current),
				fmt.Sprintf("%d", resp.Triggers.Max),
				fmt.Sprintf("%d", resp.Events.Current),
				fmt.Sprintf("%d", resp.Events.Max),
				fmt.Sprintf("%d", resp.APIRequests.CurrentRpm),
				fmt.Sprintf("%d", resp.APIRequests.MaxRpm),
			}}
			return f.WriteTable([]string{"Period", "Triggers", "Triggers Max", "Events", "Events Max", "RPM", "RPM Max"}, rows)
		default:
			fmt.Printf("Period:     %s\n", resp.Period)
			fmt.Printf("Triggers:   %d / %d\n", resp.Triggers.Current, resp.Triggers.Max)
			fmt.Printf("Events:     %d / %d\n", resp.Events.Current, resp.Events.Max)
			fmt.Printf("API RPM:    %d / %d\n", resp.APIRequests.CurrentRpm, resp.APIRequests.MaxRpm)
			return nil
		}
	},
}

var accountSetNameClear bool

var accountSetNameCmd = &cobra.Command{
	Use:   "set-name [name]",
	Short: "Set or clear the account display name (JWT-only)",
	Long: `Sets the optional display name the members of your tenants and the people you invite see instead of the bare account id.

Up to 20 characters: letters, digits, space, - _ and . only. Not unique. Use --clear to remove it.`,
	Args: cobra.MaximumNArgs(1),
	Annotations: map[string]string{
		authRequirementKey: authRequirementJWT,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		switch {
		case accountSetNameClear && len(args) > 0:
			return fmt.Errorf("pass either a name or --clear, not both")
		case !accountSetNameClear && len(args) == 0:
			return fmt.Errorf("a name is required, or pass --clear to remove it")
		}

		// The API clears the name on an empty string.
		name := ""
		if len(args) == 1 {
			name = args[0]
		}

		var resp apiclient.DtoAccountResponse
		httpResp, err := respond(&resp)(api.PatchAuthMe(bg, apiclient.DtoUpdateAccountRequest{DisplayName: &name}))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			return f.WriteObject(resp)
		default:
			if resp.DisplayName == nil {
				fmt.Println("Display name cleared")
			} else {
				fmt.Printf("Display name set to %s\n", *resp.DisplayName)
			}
			return nil
		}
	},
}

func init() {
	accountSetNameCmd.Flags().BoolVar(&accountSetNameClear, "clear", false, "Remove the display name")

	accountCmd.AddCommand(accountMeCmd, accountUsageCmd, accountSetNameCmd)
	rootCmd.AddCommand(accountCmd)
}
