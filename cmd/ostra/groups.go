package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/apiclient"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/output"
)

var groupsCmd = &cobra.Command{
	Use:   "groups",
	Short: "Manage groups",
}

var groupsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all groups",
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp []apiclient.DtoGroupResponse
		httpResp, err := respond(&resp)(api.GetGroups(bg, nil))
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
			for i, g := range resp {
				rows[i] = []string{g.ID.String(), g.Name, g.Color, g.Icon, fmt.Sprintf("%d", g.TriggerCount), fmt.Sprintf("%d", g.TotalEvents)}
			}
			return f.WriteTable([]string{"ID", "Name", "Color", "Icon", "Triggers", "Events"}, rows)
		default:
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(resp))
			for i, g := range resp {
				rows[i] = []string{g.ID.String()[:8], g.Name, g.Color, g.Icon, fmt.Sprintf("%d", g.TriggerCount), fmt.Sprintf("%d", g.TotalEvents)}
			}
			return f.WriteTable([]string{"ID", "Name", "Color", "Icon", "Triggers", "Events"}, rows)
		}
	},
}

var groupsGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get group details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp apiclient.DtoGroupResponse
		httpResp, err := respond(&resp)(api.GetGroupsID(bg, args[0]))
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
			fmt.Printf("ID:       %s\n", resp.ID)
			fmt.Printf("Name:     %s\n", resp.Name)
			fmt.Printf("Color:    %s\n", resp.Color)
			fmt.Printf("Icon:     %s\n", resp.Icon)
			fmt.Printf("Triggers: %d\n", resp.TriggerCount)
			fmt.Printf("Events:   %d\n", resp.TotalEvents)
			fmt.Printf("Created:  %s\n", resp.CreatedAt.Format("2006-01-02 15:04"))
			return nil
		}
	},
}

var (
	groupCreateName  string
	groupCreateColor string
	groupCreateIcon  string
)

var groupsCreateCmd = &cobra.Command{
	Use:     "create [name]",
	Short:   "Create a group",
	Args:    cobra.MaximumNArgs(1),
	PreRunE: bindCreateName,
	RunE: func(cmd *cobra.Command, args []string) error {
		body := apiclient.DtoCreateGroupRequest{
			Name:  groupCreateName,
			Color: groupCreateColor,
			Icon:  groupCreateIcon,
		}

		var resp apiclient.DtoGroupResponse
		httpResp, err := respond(&resp)(api.PostGroups(bg, body))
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

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, false)
			return f.WriteObject(resp)
		default:
			fmt.Printf("Created group %s (%s)\n", resp.Name, resp.ID)
			return nil
		}
	},
}

var groupsUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update a group",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		// An icon is required by the model: reject an empty one locally instead
		// of sending the null the server answers with a 400.
		if cmd.Flags().Changed("icon") {
			if icon, _ := cmd.Flags().GetString("icon"); strings.TrimSpace(icon) == "" {
				return fmt.Errorf("an icon cannot be cleared: pass an icon name")
			}
		}

		body := patchBody{}
		body.SetString(cmd, "name", "name")
		body.SetString(cmd, "color", "color")
		body.SetString(cmd, "icon", "icon")

		if len(body) == 0 {
			return fmt.Errorf("no fields to update — use flags like --name, --color, --icon")
		}

		var resp apiclient.DtoGroupResponse
		httpResp, err := respond(&resp)(api.PatchGroupsIDWithBody(bg, args[0], "application/json", jsonReader(body)))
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
			fmt.Printf("Updated group %s\n", resp.ID)
			return nil
		}
	},
}

var groupDeleteForce bool

var groupsDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a group",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if !groupDeleteForce && output.IsTTY() {
			fmt.Printf("Delete group %s? [y/N] ", args[0])
			var confirm string
			fmt.Scanln(&confirm)
			if confirm != "y" && confirm != "Y" {
				fmt.Println("Cancelled.")
				return nil
			}
		}

		httpResp, err := respond(nil)(api.DeleteGroupsID(bg, args[0]))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 && httpResp.StatusCode != 204 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Deleted group %s\n", args[0])
		}
		return nil
	},
}

var groupsTriggersCmd = &cobra.Command{
	Use:   "triggers <id>",
	Short: "List triggers in a group",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp []apiclient.DtoTriggerResponse
		httpResp, err := respond(&resp)(api.GetGroupsIDTriggers(bg, args[0]))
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
			for i, t := range resp {
				events := ""
				if t.TotalEvents != nil {
					events = fmt.Sprintf("%d", *t.TotalEvents)
				}
				rows[i] = []string{t.ID.String(), t.Name, events}
			}
			return f.WriteTable([]string{"ID", "Name", "Events"}, rows)
		default:
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(resp))
			for i, t := range resp {
				events := "-"
				if t.TotalEvents != nil {
					events = fmt.Sprintf("%d", *t.TotalEvents)
				}
				rows[i] = []string{t.ID.String()[:8], t.Name, events}
			}
			return f.WriteTable([]string{"ID", "Name", "Events"}, rows)
		}
	},
}

var (
	groupStatsFrom     string
	groupStatsTo       string
	groupStatsInterval string
)

var groupsStatsCmd = &cobra.Command{
	Use:   "stats <id>",
	Short: "Get aggregated stats for a group",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		params := &apiclient.GetGroupsIDStatsParams{
			From:     optStr(groupStatsFrom),
			To:       optStr(groupStatsTo),
			Interval: optStr(groupStatsInterval),
		}

		var resp apiclient.DtoGroupStatsResponse
		httpResp, err := respond(&resp)(api.GetGroupsIDStats(bg, args[0], params))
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
			rows := make([][]string, len(resp.Buckets))
			for i, b := range resp.Buckets {
				rows[i] = []string{b.Time, fmt.Sprintf("%d", b.Count)}
			}
			return f.WriteTable([]string{"Time", "Count"}, rows)
		default:
			fmt.Printf("Group: %s\n", resp.GroupID)
			fmt.Printf("Period: %s -> %s\n", resp.From, resp.To)
			fmt.Printf("Total:  %d\n\n", resp.Total)
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(resp.Buckets))
			for i, b := range resp.Buckets {
				rows[i] = []string{b.Time, fmt.Sprintf("%d", b.Count)}
			}
			return f.WriteTable([]string{"Time", "Count"}, rows)
		}
	},
}

func init() {
	groupsCreateCmd.Flags().StringVar(&groupCreateName, "name", "", "Group name (required, or pass it as an argument)")
	groupsCreateCmd.MarkFlagRequired("name")
	groupsCreateCmd.Flags().StringVar(&groupCreateColor, "color", "", "Color hex code (required)")
	groupsCreateCmd.MarkFlagRequired("color")
	groupsCreateCmd.Flags().StringVar(&groupCreateIcon, "icon", "", "Icon name (required)")
	groupsCreateCmd.MarkFlagRequired("icon")

	groupsUpdateCmd.Flags().String("name", "", "Group name")
	groupsUpdateCmd.Flags().String("color", "", "Color hex code")
	groupsUpdateCmd.Flags().String("icon", "", "Icon name (cannot be empty)")

	groupsDeleteCmd.Flags().BoolVar(&groupDeleteForce, "force", false, "Skip confirmation")

	groupsStatsCmd.Flags().StringVar(&groupStatsFrom, "from", "", "Start time")
	groupsStatsCmd.Flags().StringVar(&groupStatsTo, "to", "", "End time")
	groupsStatsCmd.Flags().StringVar(&groupStatsInterval, "interval", "", "Bucket interval")

	groupsCmd.AddCommand(groupsListCmd, groupsGetCmd, groupsCreateCmd, groupsUpdateCmd, groupsDeleteCmd, groupsTriggersCmd, groupsStatsCmd)
	rootCmd.AddCommand(groupsCmd)
}
