package main

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostrakon/api/internal/adapter/api/dto"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/output"
)

var tenantsCmd = &cobra.Command{
	Use:   "tenants",
	Short: "Manage tenants (organizations), members and invitations",
}

// confirmPrompt asks a yes/no question on stdout and reads the answer from
// stdin. Anything but y/Y (including EOF) is a no.
func confirmPrompt(question string) bool {
	fmt.Printf("%s [y/N] ", question)
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	answer := strings.TrimSpace(line)
	return answer == "y" || answer == "Y"
}

func printTenant(t dto.TenantResponse, role string) {
	fmt.Printf("ID:          %s\n", t.ID)
	fmt.Printf("Name:        %s\n", t.Name)
	fmt.Printf("Slug:        %s\n", t.Slug)
	if t.Description != nil && *t.Description != "" {
		fmt.Printf("Description: %s\n", *t.Description)
	}
	if t.Color != "" {
		fmt.Printf("Color:       %s\n", t.Color)
	}
	if role != "" {
		fmt.Printf("Role:        %s\n", role)
	}
	fmt.Printf("Owner:       %s\n", t.OwnerID)
	fmt.Printf("Plan:        %s\n", t.Plan)
	fmt.Printf("Triggers:    %d\n", t.TriggerCount)
	fmt.Printf("Created:     %s\n", t.CreatedAt.Format("2006-01-02 15:04"))
}

var tenantsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the tenants you belong to",
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp []dto.TenantWithRoleResponse
		httpResp, err := apiClient.Get("/tenants", nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			return f.WriteList(resp, nil)
		}
		rows := make([][]string, len(resp))
		for i, t := range resp {
			rows[i] = []string{t.ID.String(), t.Name, t.Slug, t.Role, t.Plan, fmt.Sprintf("%d", t.TriggerCount)}
		}
		headers := []string{"ID", "Name", "Slug", "Role", "Plan", "Triggers"}
		if outFormat == "csv" {
			return output.NewCSVFormatter(os.Stdout).WriteTable(headers, rows)
		}
		return output.NewTableFormatter(os.Stdout).WriteTable(headers, rows)
	},
}

var tenantsGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get tenant details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp dto.TenantWithRoleResponse
		httpResp, err := apiClient.Get("/tenants/"+url.PathEscape(args[0]), nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(resp)
		}
		printTenant(resp.TenantResponse, resp.Role)
		return nil
	},
}

var (
	tenantCreateName        string
	tenantCreateSlug        string
	tenantCreateDescription string
	tenantCreateColor       string
)

var tenantsCreateCmd = &cobra.Command{
	Use:     "create [name]",
	Short:   "Create a tenant",
	Args:    cobra.MaximumNArgs(1),
	PreRunE: bindCreateName,
	RunE: func(cmd *cobra.Command, args []string) error {
		body := dto.CreateTenantRequest{
			Name:  tenantCreateName,
			Slug:  tenantCreateSlug,
			Color: tenantCreateColor,
		}
		if cmd.Flags().Changed("description") {
			body.Description = &tenantCreateDescription
		}

		var resp dto.TenantResponse
		httpResp, err := apiClient.Post("/tenants", body, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 201 {
			return handleAPIError(httpResp)
		}

		if flagQuiet {
			fmt.Println(resp.ID)
			return nil
		}
		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, false).WriteObject(resp)
		}
		fmt.Printf("Created tenant %s (%s)\n", resp.Name, resp.ID)
		return nil
	},
}

var tenantsUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update a tenant",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		// The server ignores an empty name: say so instead of answering 200
		// for a change that did not happen.
		if cmd.Flags().Changed("name") {
			if name, _ := cmd.Flags().GetString("name"); strings.TrimSpace(name) == "" {
				return fmt.Errorf("a name cannot be cleared: pass a name")
			}
		}

		// The API clears the colour and the description with an empty string
		// (a JSON null cannot be told from an absent field there), so these
		// two use the direct setter, not the null one.
		body := patchBody{}
		body.SetStringDirect(cmd, "name", "name")
		body.SetStringDirect(cmd, "description", "description")
		body.SetStringDirect(cmd, "color", "color")

		if len(body) == 0 {
			return fmt.Errorf("no fields to update — use flags like --name, --description, --color")
		}

		var resp dto.TenantResponse
		httpResp, err := apiClient.Patch("/tenants/"+url.PathEscape(args[0]), body, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(resp)
		}
		fmt.Printf("Updated tenant %s\n", resp.ID)
		return nil
	},
}

var (
	tenantDeleteYes              bool
	tenantDeleteTransferTriggers bool
)

var tenantsDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a tenant (owner only)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if !tenantDeleteYes {
			question := fmt.Sprintf("Delete tenant %s and its triggers with their events?", args[0])
			if tenantDeleteTransferTriggers {
				question = fmt.Sprintf("Delete tenant %s and move its triggers to your account?", args[0])
			}
			if !confirmPrompt(question) {
				fmt.Println("Cancelled.")
				return nil
			}
		}

		body := dto.DeleteTenantRequest{TransferTriggers: tenantDeleteTransferTriggers}
		httpResp, err := apiClient.Delete("/tenants/"+url.PathEscape(args[0]), body, nil)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 && httpResp.StatusCode != 204 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Deleted tenant %s\n", args[0])
		}
		return nil
	},
}

var tenantsLeaveCmd = &cobra.Command{
	Use:   "leave <tenant>",
	Short: "Leave a tenant (not allowed for the owner)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		httpResp, err := apiClient.Post("/tenants/"+url.PathEscape(args[0])+"/leave", nil, nil)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Left tenant %s\n", args[0])
		}
		return nil
	},
}

// --- Members ---

var tenantsMembersCmd = &cobra.Command{
	Use:   "members",
	Short: "Manage tenant members",
}

var tenantsMembersListCmd = &cobra.Command{
	Use:   "list <tenant>",
	Short: "List the members of a tenant",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp []dto.TenantMemberResponse
		httpResp, err := apiClient.Get("/tenants/"+url.PathEscape(args[0])+"/members", nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteList(resp, nil)
		}
		rows := make([][]string, len(resp))
		for i, m := range resp {
			name := ""
			if m.DisplayName != nil {
				name = *m.DisplayName
			}
			if name == "" && outFormat != "csv" {
				name = "-"
			}
			rows[i] = []string{m.ID.String(), m.AccountID.String(), name, m.Role, m.JoinedAt.Format("2006-01-02")}
		}
		headers := []string{"Member", "Account", "Name", "Role", "Joined"}
		if outFormat == "csv" {
			return output.NewCSVFormatter(os.Stdout).WriteTable(headers, rows)
		}
		return output.NewTableFormatter(os.Stdout).WriteTable(headers, rows)
	},
}

var tenantsMembersSetRoleCmd = &cobra.Command{
	Use:   "set-role <tenant> <member> <role>",
	Short: "Change a member's role (admin, member or viewer)",
	Long:  "Change a member's role. <member> is the member ID shown by `members list` (first column), not the account ID.",
	Args:  cobra.ExactArgs(3),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := dto.UpdateMemberRoleRequest{Role: args[2]}
		var resp dto.TenantMemberResponse
		path := "/tenants/" + url.PathEscape(args[0]) + "/members/" + url.PathEscape(args[1])
		httpResp, err := apiClient.Patch(path, body, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(resp)
		}
		if !flagQuiet {
			fmt.Printf("Member %s is now %s\n", resp.ID, resp.Role)
		}
		return nil
	},
}

var tenantsMembersRemoveCmd = &cobra.Command{
	Use:   "remove <tenant> <member>",
	Short: "Remove a member from a tenant",
	Long:  "Remove a member. <member> is the member ID shown by `members list` (first column), not the account ID.",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/tenants/" + url.PathEscape(args[0]) + "/members/" + url.PathEscape(args[1])
		httpResp, err := apiClient.Delete(path, nil, nil)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 && httpResp.StatusCode != 204 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Removed member %s\n", args[1])
		}
		return nil
	},
}

// --- Invitations ---

var tenantsInvitationsCmd = &cobra.Command{
	Use:   "invitations",
	Short: "Manage tenant invitations",
}

func invitationStatus(inv dto.TenantInvitationResponse) string {
	switch {
	case inv.UsedAt != nil:
		return "used"
	case inv.ExpiresAt.Before(time.Now()):
		return "expired"
	default:
		return "pending"
	}
}

var tenantsInvitationsListCmd = &cobra.Command{
	Use:   "list <tenant>",
	Short: "List the invitations of a tenant",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp []dto.TenantInvitationResponse
		httpResp, err := apiClient.Get("/tenants/"+url.PathEscape(args[0])+"/invitations", nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteList(resp, nil)
		}
		rows := make([][]string, len(resp))
		for i, inv := range resp {
			rows[i] = []string{inv.ID.String(), inv.TokenPreview, inv.Role, inv.ExpiresAt.Format("2006-01-02 15:04"), invitationStatus(inv)}
		}
		headers := []string{"ID", "Token", "Role", "Expires", "Status"}
		if outFormat == "csv" {
			return output.NewCSVFormatter(os.Stdout).WriteTable(headers, rows)
		}
		return output.NewTableFormatter(os.Stdout).WriteTable(headers, rows)
	},
}

var (
	invitationCreateRole      string
	invitationCreateExpiresIn int
)

var tenantsInvitationsCreateCmd = &cobra.Command{
	Use:   "create <tenant>",
	Short: "Create an invitation",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := dto.CreateTenantInvitationRequest{
			Role:      invitationCreateRole,
			ExpiresIn: invitationCreateExpiresIn,
		}

		var resp dto.TenantInvitationResponse
		httpResp, err := apiClient.Post("/tenants/"+url.PathEscape(args[0])+"/invitations", body, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 201 {
			return handleAPIError(httpResp)
		}

		if flagQuiet {
			fmt.Println(resp.Token)
			return nil
		}
		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, false).WriteObject(resp)
		}
		fmt.Printf("ID:      %s\n", resp.ID)
		fmt.Printf("Role:    %s\n", resp.Role)
		fmt.Printf("Expires: %s\n", resp.ExpiresAt.Format("2006-01-02 15:04"))
		fmt.Printf("Token:   %s\n", resp.Token)
		fmt.Printf("Link:    /#/invitations/%s (on the web app)\n", resp.Token)
		fmt.Println()
		fmt.Println("Share the link or the token. Accept with: ostra tenants invitations accept <token>")
		return nil
	},
}

var tenantsInvitationsRevokeCmd = &cobra.Command{
	Use:   "revoke <tenant> <invitation>",
	Short: "Revoke an invitation",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "/tenants/" + url.PathEscape(args[0]) + "/invitations/" + url.PathEscape(args[1])
		httpResp, err := apiClient.Delete(path, nil, nil)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 && httpResp.StatusCode != 204 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Revoked invitation %s\n", args[1])
		}
		return nil
	},
}

var tenantsInvitationsShowCmd = &cobra.Command{
	Use:   "show <token>",
	Short: "Preview an invitation before accepting it",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp dto.InvitationPreviewResponse
		httpResp, err := apiClient.Get("/tenants/invitations/"+url.PathEscape(args[0]), nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(resp)
		}
		fmt.Printf("Tenant:     %s (%s)\n", resp.TenantName, resp.TenantSlug)
		fmt.Printf("Tenant ID:  %s\n", resp.TenantID)
		fmt.Printf("Role:       %s\n", resp.Role)
		fmt.Printf("Expires:    %s\n", resp.ExpiresAt.Format("2006-01-02 15:04"))
		if resp.InviterDisplayName != nil {
			fmt.Printf("Invited by: %s\n", *resp.InviterDisplayName)
		}
		return nil
	},
}

var tenantsInvitationsAcceptCmd = &cobra.Command{
	Use:   "accept <token>",
	Short: "Accept an invitation and join the tenant",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp dto.TenantMemberResponse
		httpResp, err := apiClient.Post("/tenants/invitations/"+url.PathEscape(args[0])+"/accept", nil, &resp)
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(resp)
		}
		if !flagQuiet {
			fmt.Printf("Joined tenant %s as %s\n", resp.TenantID, resp.Role)
		}
		return nil
	},
}

func init() {
	tenantsCreateCmd.Flags().StringVar(&tenantCreateName, "name", "", "Tenant name (required, or pass it as an argument)")
	tenantsCreateCmd.MarkFlagRequired("name")
	tenantsCreateCmd.Flags().StringVar(&tenantCreateSlug, "slug", "", "URL slug (3-50 lowercase alphanumerics and hyphens, generated when omitted)")
	tenantsCreateCmd.Flags().StringVar(&tenantCreateDescription, "description", "", "Description")
	tenantsCreateCmd.Flags().StringVar(&tenantCreateColor, "color", "", "Color hex code")

	tenantsUpdateCmd.Flags().String("name", "", "Tenant name (cannot be empty)")
	tenantsUpdateCmd.Flags().String("description", "", "Description (empty clears it)")
	tenantsUpdateCmd.Flags().String("color", "", "Color hex code (empty clears it)")

	tenantsDeleteCmd.Flags().BoolVarP(&tenantDeleteYes, "yes", "y", false, "Skip confirmation")
	tenantsDeleteCmd.Flags().BoolVar(&tenantDeleteTransferTriggers, "transfer-triggers", false, "Move the triggers to your account instead of deleting them")

	tenantsInvitationsCreateCmd.Flags().StringVar(&invitationCreateRole, "role", "", "Role of the invitee: admin, member or viewer (default member)")
	tenantsInvitationsCreateCmd.Flags().IntVar(&invitationCreateExpiresIn, "expires-in", 0, "Validity in hours (default 168)")

	tenantsMembersCmd.AddCommand(tenantsMembersListCmd, tenantsMembersSetRoleCmd, tenantsMembersRemoveCmd)
	tenantsInvitationsCmd.AddCommand(tenantsInvitationsListCmd, tenantsInvitationsCreateCmd, tenantsInvitationsRevokeCmd, tenantsInvitationsShowCmd, tenantsInvitationsAcceptCmd)
	tenantsCmd.AddCommand(tenantsListCmd, tenantsGetCmd, tenantsCreateCmd, tenantsUpdateCmd, tenantsDeleteCmd, tenantsLeaveCmd, tenantsMembersCmd, tenantsInvitationsCmd)
	rootCmd.AddCommand(tenantsCmd)
}
