package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/output"
)

// panesAuthMessage is the local error of every panes command run with an API
// key: the routes are JWT-only server-side.
const panesAuthMessage = "panes require a login session (ostra auth login), API keys are not accepted"

// paneAnnotations marks a panes command as JWT-only with the panes message.
func paneAnnotations(csv bool) map[string]string {
	a := map[string]string{
		authRequirementKey:        authRequirementJWT,
		authRequirementMessageKey: panesAuthMessage,
	}
	if csv {
		a[outputCSVKey] = outputCSVSupported
	}
	return a
}

var panesCmd = &cobra.Command{
	Use:   "panes",
	Short: "Manage Explore panes (login session required)",
}

func paneRows(panes []apiclient.DtoPaneResponse) [][]string {
	rows := make([][]string, len(panes))
	for i, p := range panes {
		rows[i] = []string{p.ID.String(), p.Name, p.ScopeType, p.ScopeID.String(), string(p.Config.Viz), p.Config.Dimension, string(p.Width), fmt.Sprintf("%d", p.Position), fmt.Sprintf("%t", p.Public)}
	}
	return rows
}

var (
	paneListTrigger string
	paneListGroup   string
)

var panesListCmd = &cobra.Command{
	Use:         "list",
	Short:       "List your panes (all, or those of a trigger or a group)",
	Annotations: paneAnnotations(true),
	RunE: func(cmd *cobra.Command, args []string) error {
		if paneListTrigger != "" && paneListGroup != "" {
			return fmt.Errorf("--trigger and --group are mutually exclusive")
		}
		var resp []apiclient.DtoPaneResponse
		var httpResp *client.Response
		var err error
		switch {
		case paneListTrigger != "":
			httpResp, err = respond(&resp)(api.GetTriggersIDPanes(bg, paneListTrigger))
		case paneListGroup != "":
			httpResp, err = respond(&resp)(api.GetGroupsIDPanes(bg, paneListGroup))
		default:
			httpResp, err = respond(&resp)(api.GetPanes(bg))
		}
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteList(resp, nil)
		}
		headers := []string{"ID", "Name", "Scope", "Scope ID", "Viz", "Dimension", "Width", "Position", "Public"}
		if outFormat == "csv" {
			return output.NewCSVFormatter(os.Stdout).WriteTable(headers, paneRows(resp))
		}
		if err := output.NewTableFormatter(os.Stdout).WriteTable(headers, paneRows(resp)); err != nil {
			return err
		}
		if !flagQuiet {
			fmt.Printf("%d pane(s)\n", len(resp))
		}
		return nil
	},
}

// paneConfigFlags registers the flags that map onto the fields of a pane
// config; create and update share them.
func paneConfigFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.String("viz", "", "Visualization: heatmap, punchcard, map, bars, donut, cols, line, table, stack")
	f.String("dimension", "", "Dimension, e.g. metadata.hour")
	f.String("cross", "", "Second dimension (empty clears it)")
	f.String("range", "", "Range: 1h, 6h, 24h, 7d, 30d (empty follows the page)")
	f.String("interval", "", "Bucket size: 1m, 5m, 30m, 1h, 6h, 1d")
	f.String("filters", "", "Filters as a JSON object ({} or null clears them)")
}

// applyPaneConfigFlags overlays the config flags that were passed onto cfg.
func applyPaneConfigFlags(cmd *cobra.Command, cfg *apiclient.DomainPaneConfig) error {
	f := cmd.Flags()
	if f.Changed("viz") {
		v, _ := f.GetString("viz")
		cfg.Viz = apiclient.DomainPaneViz(v)
	}
	if f.Changed("dimension") {
		cfg.Dimension, _ = f.GetString("dimension")
	}
	if f.Changed("cross") {
		v, _ := f.GetString("cross")
		cfg.Cross = optStr(v)
	}
	if f.Changed("range") {
		v, _ := f.GetString("range")
		cfg.Range = (*apiclient.DomainPaneRange)(optStr(v))
	}
	if f.Changed("interval") {
		v, _ := f.GetString("interval")
		cfg.Interval = apiclient.DomainPaneInterval(v)
	}
	if f.Changed("filters") {
		raw, _ := f.GetString("filters")
		var filters map[string]any
		if err := json.Unmarshal([]byte(raw), &filters); err != nil {
			return fmt.Errorf("--filters must be a JSON object: %w", err)
		}
		cfg.Filters = &filters
	}
	return nil
}

func paneConfigChanged(cmd *cobra.Command) bool {
	for _, name := range []string{"viz", "dimension", "cross", "range", "interval", "filters"} {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

var (
	paneCreateTrigger string
	paneCreateGroup   string
	paneCreateName    string
)

var panesCreateCmd = &cobra.Command{
	Use:         "create",
	Short:       "Create a pane on a trigger or a group",
	Annotations: paneAnnotations(false),
	RunE: func(cmd *cobra.Command, args []string) error {
		if (paneCreateTrigger == "") == (paneCreateGroup == "") {
			return fmt.Errorf("pass exactly one of --trigger or --group")
		}
		scopeType, scopeID := "trigger", paneCreateTrigger
		if paneCreateGroup != "" {
			scopeType, scopeID = "group", paneCreateGroup
		}
		id, err := uuid.Parse(scopeID)
		if err != nil {
			return fmt.Errorf("invalid %s id: %w", scopeType, err)
		}

		var cfg apiclient.DomainPaneConfig
		if err := applyPaneConfigFlags(cmd, &cfg); err != nil {
			return err
		}

		body := apiclient.DtoCreatePaneRequest{ScopeType: scopeType, ScopeID: id, Name: paneCreateName, Config: cfg}
		var resp apiclient.DtoPaneResponse
		httpResp, err := respond(&resp)(api.PostPanes(bg, body))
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
		fmt.Printf("Created pane %s (%s)\n", resp.Name, resp.ID)
		return nil
	},
}

// publicPaneError makes the 403 of a --public update readable: the server only says
// "no access to this scope", the cause is the missing manage right on the trigger.
// A 400 already carries the server reason (not a trigger pane, server-generated key).
func publicPaneError(err error) error {
	var ee *exitError
	if errors.As(err, &ee) && ee.code == 3 {
		return newExitError(3, ee.errCode, "changing a pane's public flag needs the manage right on its trigger ("+ee.message+")")
	}
	return err
}

// updatePaneForbiddenError explains a 403 of an update that does not set --public: the
// API rechecks the manage right on the trigger for any change to a public pane.
func updatePaneForbiddenError(err error) error {
	var ee *exitError
	if errors.As(err, &ee) && ee.code == 3 {
		return newExitError(3, ee.errCode, ee.message+" (if the pane is public, changing it needs the manage right on its trigger; --public=false always works)")
	}
	return err
}

var panesUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update a pane",
	Long: "Update a pane. The API replaces the whole config, so when a config flag is passed " +
		"ostra reads the current config (GET /panes) and sends it back with your changes.",
	Args:        cobra.ExactArgs(1),
	Annotations: paneAnnotations(false),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := patchBody{}
		body.SetStringDirect(cmd, "name", "name")
		body.SetStringDirect(cmd, "width", "width")
		if cmd.Flags().Changed("public") {
			body["public"], _ = cmd.Flags().GetBool("public")
		}

		if paneConfigChanged(cmd) {
			var panes []apiclient.DtoPaneResponse
			httpResp, err := respond(&panes)(api.GetPanes(bg))
			if err != nil {
				return err
			}
			if httpResp.StatusCode != 200 {
				return handleAPIError(httpResp)
			}
			wantID, err := uuid.Parse(args[0])
			if err != nil {
				return newExitError(4, "not_found", "pane not found")
			}
			var current *apiclient.DtoPaneResponse
			for i := range panes {
				if panes[i].ID == wantID {
					current = &panes[i]
					break
				}
			}
			if current == nil {
				return newExitError(4, "not_found", "pane not found")
			}
			cfg := current.Config
			if err := applyPaneConfigFlags(cmd, &cfg); err != nil {
				return err
			}
			body["config"] = cfg
		}

		if len(body) == 0 {
			return fmt.Errorf("no fields to update — use flags like --name, --width, --viz, --dimension")
		}

		var resp apiclient.DtoPaneResponse
		httpResp, err := respond(&resp)(api.PatchPanesIDWithBody(bg, args[0], "application/json", jsonReader(body)))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			apiErr := handleAPIError(httpResp)
			if pub, _ := cmd.Flags().GetBool("public"); pub && cmd.Flags().Changed("public") {
				apiErr = publicPaneError(apiErr)
			} else {
				apiErr = updatePaneForbiddenError(apiErr)
			}
			return apiErr
		}

		if outFormat == "json" {
			return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(resp)
		}
		fmt.Printf("Updated pane %s\n", resp.ID)
		return nil
	},
}

var panesDeleteCmd = &cobra.Command{
	Use:         "delete <id>",
	Short:       "Delete a pane",
	Args:        cobra.ExactArgs(1),
	Annotations: paneAnnotations(false),
	RunE: func(cmd *cobra.Command, args []string) error {
		httpResp, err := respond(nil)(api.DeletePanesID(bg, args[0]))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 && httpResp.StatusCode != 204 {
			return handleAPIError(httpResp)
		}

		if !flagQuiet {
			fmt.Printf("Deleted pane %s\n", args[0])
		}
		return nil
	},
}

func init() {
	panesListCmd.Flags().StringVar(&paneListTrigger, "trigger", "", "Only the panes of this trigger")
	panesListCmd.Flags().StringVar(&paneListGroup, "group", "", "Only the panes of this group")

	panesCreateCmd.Flags().StringVar(&paneCreateTrigger, "trigger", "", "Trigger to attach the pane to (scope_type trigger)")
	panesCreateCmd.Flags().StringVar(&paneCreateGroup, "group", "", "Group to attach the pane to (scope_type group)")
	panesCreateCmd.Flags().StringVar(&paneCreateName, "name", "", "Pane name (required)")
	panesCreateCmd.MarkFlagRequired("name")
	paneConfigFlags(panesCreateCmd)
	for _, req := range []string{"viz", "dimension", "interval"} {
		panesCreateCmd.MarkFlagRequired(req)
	}

	panesUpdateCmd.Flags().String("name", "", "Pane name")
	panesUpdateCmd.Flags().String("width", "", "Width: half or full")
	panesUpdateCmd.Flags().Bool("public", false, "Make the pane public (--public=false makes it private); needs manage right on the trigger")
	paneConfigFlags(panesUpdateCmd)

	panesCmd.AddCommand(panesListCmd, panesCreateCmd, panesUpdateCmd, panesDeleteCmd)
	rootCmd.AddCommand(panesCmd)
}
