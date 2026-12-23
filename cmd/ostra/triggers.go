package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/output"
)

var triggersCmd = &cobra.Command{
	Use:   "triggers",
	Short: "Manage triggers",
}

var triggersListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all triggers",
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var resp []apiclient.DtoTriggerResponse
		httpResp, err := respond(&resp)(api.GetTriggers(bg, nil))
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
				groupID := ""
				if t.GroupID != nil {
					groupID = t.GroupID.String()
				}
				rows[i] = []string{t.ID.String(), t.Name, events, groupID}
			}
			return f.WriteTable([]string{"ID", "Name", "Events", "Group"}, rows)
		default:
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(resp))
			for i, t := range resp {
				events := "-"
				if t.TotalEvents != nil {
					events = fmt.Sprintf("%d", *t.TotalEvents)
				}
				groupID := "-"
				if t.GroupID != nil {
					groupID = t.GroupID.String()[:8]
				}
				rows[i] = []string{t.ID.String()[:8], t.Name, events, groupID}
			}
			return f.WriteTable([]string{"ID", "Name", "Events", "Group"}, rows)
		}
	},
}

var triggersGetCmd = &cobra.Command{
	Use:   "get <trigger-or-alias>",
	Short: "Get trigger details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := resolveTrigger(args[0])
		if err != nil {
			return err
		}
		var resp apiclient.DtoTriggerResponse
		httpResp, err := respond(&resp)(api.GetTriggersID(bg, id))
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
			fmt.Printf("ID:          %s\n", resp.ID)
			fmt.Printf("Name:        %s\n", resp.Name)
			if resp.Description != nil {
				fmt.Printf("Description: %s\n", *resp.Description)
			}
			if resp.Color != nil {
				fmt.Printf("Color:       %s\n", *resp.Color)
			}
			fmt.Printf("Tags:        %s\n", strings.Join(resp.Tags, ", "))
			fmt.Printf("Event Mode:  %s\n", resp.EventMode)
			if resp.TotalEvents != nil {
				fmt.Printf("Events:      %d\n", *resp.TotalEvents)
			}
			if resp.GroupID != nil {
				fmt.Printf("Group:       %s\n", resp.GroupID)
			}
			fmt.Printf("Public:      %v\n", resp.AllowPublicEvents)
			fmt.Printf("Created:     %s\n", resp.CreatedAt.Format("2006-01-02 15:04"))
			return nil
		}
	},
}

var (
	triggerCreateName  string
	triggerCreateColor string
	triggerCreateDesc  string
	triggerCreateTags  string
)

var triggersCreateCmd = &cobra.Command{
	Use:     "create [name]",
	Short:   "Create a trigger",
	Args:    cobra.MaximumNArgs(1),
	PreRunE: bindCreateName,
	RunE: func(cmd *cobra.Command, args []string) error {
		body := apiclient.DtoCreateTriggerRequest{
			Name: triggerCreateName,
		}
		if triggerCreateColor != "" {
			body.Color = &triggerCreateColor
		}
		if triggerCreateDesc != "" {
			body.Description = &triggerCreateDesc
		}
		if triggerCreateTags != "" {
			tags := strings.Split(triggerCreateTags, ",")
			body.Tags = &tags
		}

		var resp apiclient.DtoTriggerResponse
		httpResp, err := respond(&resp)(api.PostTriggers(bg, body))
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
			fmt.Printf("Created trigger %s (%s)\n", resp.Name, resp.ID)
			return nil
		}
	},
}

var triggersUpdateCmd = &cobra.Command{
	Use:   "update <trigger-or-alias>",
	Short: "Update a trigger",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := patchBody{}
		body.SetString(cmd, "name", "name")
		body.SetString(cmd, "color", "color")
		body.SetString(cmd, "description", "description")
		body.SetString(cmd, "group", "group_id")

		if cmd.Flags().Changed("tags") {
			val, _ := cmd.Flags().GetString("tags")
			if val == "" {
				body["tags"] = nil
			} else {
				body["tags"] = strings.Split(val, ",")
			}
		}

		if len(body) == 0 {
			return fmt.Errorf("no fields to update — use flags like --name, --color, --group")
		}

		id, err := resolveTrigger(args[0])
		if err != nil {
			return err
		}

		var resp apiclient.DtoTriggerResponse
		httpResp, err := respond(&resp)(api.PatchTriggersIDWithBody(bg, id, "application/json", jsonReader(body)))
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
			fmt.Printf("Updated trigger %s\n", resp.ID)
			return nil
		}
	},
}

var triggerDeleteForce bool

var triggersDeleteCmd = &cobra.Command{
	Use:   "delete <trigger-or-alias>",
	Short: "Delete a trigger",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := resolveTrigger(args[0])
		if err != nil {
			return err
		}
		if !triggerDeleteForce && output.IsTTY() {
			fmt.Printf("Delete trigger %s? [y/N] ", id)
			var confirm string
			fmt.Scanln(&confirm)
			if confirm != "y" && confirm != "Y" {
				fmt.Println("Cancelled.")
				return nil
			}
		}

		httpResp, err := respond(nil)(api.DeleteTriggersID(bg, id))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 && httpResp.StatusCode != 204 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Deleted trigger %s\n", id)
		}
		return nil
	},
}

var triggersMetadataCmd = &cobra.Command{
	Use:   "metadata <trigger-or-alias>",
	Short: "Show discovered metadata schema",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := resolveTrigger(args[0])
		if err != nil {
			return err
		}
		var resp apiclient.DtoMetadataSchemaResponse
		httpResp, err := respond(&resp)(api.GetTriggersIDMetadata(bg, id))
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
			keys := make([]string, 0, len(resp.Fields))
			for k := range resp.Fields {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			rows := make([][]string, 0, len(keys))
			for _, k := range keys {
				rows = append(rows, []string{k, resp.Fields[k]})
			}
			return f.WriteTable([]string{"Field", "Type"}, rows)
		default:
			fmt.Printf("Trigger:  %s\n", resp.TriggerID)
			fmt.Printf("Analyzed: %d events\n\n", resp.TotalEventsAnalyzed)
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, 0, len(resp.Fields))
			for k, v := range resp.Fields {
				rows = append(rows, []string{k, v})
			}
			return f.WriteTable([]string{"Field", "Type"}, rows)
		}
	},
}

func init() {
	triggersCreateCmd.Flags().StringVar(&triggerCreateName, "name", "", "Trigger name (required, or pass it as an argument)")
	triggersCreateCmd.MarkFlagRequired("name")
	triggersCreateCmd.Flags().StringVar(&triggerCreateColor, "color", "", "Color hex code")
	triggersCreateCmd.Flags().StringVar(&triggerCreateDesc, "description", "", "Description")
	triggersCreateCmd.Flags().StringVar(&triggerCreateTags, "tags", "", "Comma-separated tags")

	triggersUpdateCmd.Flags().String("name", "", "Trigger name")
	triggersUpdateCmd.Flags().String("color", "", "Color hex code")
	triggersUpdateCmd.Flags().String("description", "", "Description")
	triggersUpdateCmd.Flags().String("tags", "", "Comma-separated tags")
	triggersUpdateCmd.Flags().String("group", "", "Group ID")

	triggersDeleteCmd.Flags().BoolVar(&triggerDeleteForce, "force", false, "Skip confirmation")

	triggersCmd.AddCommand(triggersListCmd, triggersGetCmd, triggersCreateCmd, triggersUpdateCmd, triggersDeleteCmd, triggersMetadataCmd)
	rootCmd.AddCommand(triggersCmd)
}
