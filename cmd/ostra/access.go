package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/apiclient"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/output"
)

var apiKeysCmd = &cobra.Command{
	Use:   "api-keys",
	Short: "Manage API keys (JWT auth required)",
}

var apiKeysListCmd = &cobra.Command{
	Use:   "list",
	Short: "List API keys",
	Annotations: map[string]string{
		authRequirementKey: authRequirementJWT,
		outputCSVKey:       outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp []apiclient.DtoAPIKeyResponse
		httpResp, err := respond(&resp)(api.GetKeys(bg))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			return f.WriteList(resp, nil)
		case "csv":
			f := output.NewCSVFormatter(os.Stdout)
			rows := make([][]string, len(resp))
			for i, k := range resp {
				lastUsed := ""
				if k.LastUsedAt != nil {
					lastUsed = k.LastUsedAt.Format("2006-01-02 15:04")
				}
				rows[i] = []string{k.ID, k.Name, strings.Join(k.Scopes, ","), k.CreatedAt.Format("2006-01-02"), lastUsed}
			}
			return f.WriteTable([]string{"ID", "Name", "Scopes", "Created", "Last Used"}, rows)
		default:
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(resp))
			for i, k := range resp {
				lastUsed := "-"
				if k.LastUsedAt != nil {
					lastUsed = k.LastUsedAt.Format("2006-01-02 15:04")
				}
				scopes := strings.Join(k.Scopes, ", ")
				if len(scopes) > 40 {
					scopes = scopes[:37] + "..."
				}
				rows[i] = []string{k.ID, k.Name, scopes, k.CreatedAt.Format("2006-01-02"), lastUsed}
			}
			return f.WriteTable([]string{"ID", "Name", "Scopes", "Created", "Last Used"}, rows)
		}
	},
}

var (
	apiKeyCreateName   string
	apiKeyCreateScopes string
)

var apiKeysCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create an API key",
	Annotations: map[string]string{
		authRequirementKey: authRequirementJWT,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		body := apiclient.DtoCreateAPIKeyRequest{
			Name:   apiKeyCreateName,
			Scopes: strings.Split(apiKeyCreateScopes, ","),
		}

		var resp apiclient.DtoAPIKeyCreatedResponse
		httpResp, err := respond(&resp)(api.PostKeys(bg, body))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 201 {
			return handleAPIError(httpResp)
		}

		if flagQuiet {
			fmt.Println(resp.Key)
			return nil
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, false)
			return f.WriteObject(resp)
		default:
			fmt.Printf("ID:     %s\n", resp.ID)
			fmt.Printf("Name:   %s\n", resp.Name)
			fmt.Printf("Key:    %s\n", resp.Key)
			fmt.Printf("Scopes: %s\n", strings.Join(resp.Scopes, ", "))
			fmt.Println()
			fmt.Println("Save this key — it won't be shown again.")
			return nil
		}
	},
}

var apiKeysRevokeCmd = &cobra.Command{
	Use:   "revoke <id>",
	Short: "Revoke an API key",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		authRequirementKey: authRequirementJWT,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		httpResp, err := respond(nil)(api.DeleteKeysID(bg, args[0]))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 && httpResp.StatusCode != 204 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Revoked API key %s\n", args[0])
		}
		return nil
	},
}

func init() {
	apiKeysCreateCmd.Flags().StringVar(&apiKeyCreateName, "name", "", "Key name (required)")
	apiKeysCreateCmd.MarkFlagRequired("name")
	apiKeysCreateCmd.Flags().StringVar(&apiKeyCreateScopes, "scopes", "", "Comma-separated scopes (required)")
	apiKeysCreateCmd.MarkFlagRequired("scopes")

	apiKeysCmd.AddCommand(apiKeysListCmd, apiKeysCreateCmd, apiKeysRevokeCmd)
	rootCmd.AddCommand(apiKeysCmd)
}
