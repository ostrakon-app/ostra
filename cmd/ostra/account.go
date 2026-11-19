package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/hokanosekai/becounted/api/internal/adapter/api/dto"
	"github.com/hokanosekai/becounted/api/internal/cli/output"
)

var accountCmd = &cobra.Command{
	Use:   "account",
	Short: "Account information",
}

var accountMeCmd = &cobra.Command{
	Use:   "me",
	Short: "Show account info",
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp dto.AccountResponse
		httpResp, err := apiClient.Get("/auth/me", nil, &resp)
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
			fmt.Printf("Plan:         %s\n", resp.Plan)
			fmt.Printf("RPM:          %d\n", resp.Limits.RPM)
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
		var resp dto.UsageResponse
		httpResp, err := apiClient.Get("/account/usage", nil, &resp)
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
				fmt.Sprintf("%d", resp.APIRequests.CurrentRPM),
				fmt.Sprintf("%d", resp.APIRequests.MaxRPM),
			}}
			return f.WriteTable([]string{"Period", "Triggers", "Triggers Max", "Events", "Events Max", "RPM", "RPM Max"}, rows)
		default:
			fmt.Printf("Period:     %s\n", resp.Period)
			fmt.Printf("Triggers:   %d / %d\n", resp.Triggers.Current, resp.Triggers.Max)
			fmt.Printf("Events:     %d / %d\n", resp.Events.Current, resp.Events.Max)
			fmt.Printf("API RPM:    %d / %d\n", resp.APIRequests.CurrentRPM, resp.APIRequests.MaxRPM)
			return nil
		}
	},
}

func init() {
	accountCmd.AddCommand(accountMeCmd, accountUsageCmd)
	rootCmd.AddCommand(accountCmd)
}
