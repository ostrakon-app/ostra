package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/config"
	"github.com/ostrakon-app/ostra/internal/hook"
	"github.com/ostrakon-app/ostra/internal/output"
)

const hookSetupNeedsLogin = "hook setup needs a login session to create the hook's API key: run `ostra login`, " +
	"and drop --api-key, OSTRA_API_KEY or the API key of the config file if one is set"

var (
	hookSetupGroup  string
	hookSetupDryRun bool
)

// hookSetupCmd is a normal command: unlike the hook itself it reports its errors.
var hookSetupCmd = &cobra.Command{
	Use:   "setup <agent>",
	Short: "Create the group, triggers and API key the hook of a coding agent needs",
	Long: `Make ` + "`ostra hook <agent> <event>`" + ` work: find or create the triggers of the
agent and their group, create an API key limited to reading, creating and hitting
triggers, and write it and hooks.json in the ostra config directory. Agents: codex.

It needs a login session (ostra login). Running it again changes nothing. It does
not install the hooks in the agent.`,
	Args: cobra.ExactArgs(1),
	Annotations: map[string]string{
		authRequirementKey:        authRequirementJWT,
		authRequirementMessageKey: hookSetupNeedsLogin,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if method, _ := authResolver.Resolve(); method != "jwt" {
			return newExitError(client.MapExitCode(http.StatusUnauthorized), "unauthorized", hookSetupNeedsLogin)
		}
		fileCfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		opts := hook.SetupOptions{
			Agent: args[0], Session: apiClient, DryRun: hookSetupDryRun,
			Endpoint: cfg.Endpoint, EndpointFlag: flagEndpoint != "", FileEndpoint: fileCfg.Endpoint,
			UserAgent: userAgentString(), Timeout: cfg.Timeout, ConnectTimeout: cfg.ConnectTimeout,
		}
		if cmd.Flags().Changed("group") {
			opts.Group = &hookSetupGroup
		}
		report, err := hook.Setup(opts)
		if err != nil {
			return hookSetupError(err)
		}
		if err := printSetup(report); err != nil {
			return err
		}
		if !report.Failed && !report.Unconfirmed {
			return nil
		}
		code := 1
		switch {
		case report.TimedOut:
			code = client.ExitTimeout
		case report.FailedStatus != 0:
			code = client.MapExitCode(report.FailedStatus)
		}
		return &exitError{code: max(code, 1), errCode: "setup_incomplete", message: "setup is incomplete", silent: true}
	},
}

func hookSetupError(err error) error {
	var se *hook.SetupError
	if !errors.As(err, &se) {
		return err
	}
	code, name := 1, "setup_failed"
	switch {
	case errors.Is(err, client.ErrTimeout):
		code, name = client.ExitTimeout, "timeout"
	case se.Status != 0:
		code = max(client.MapExitCode(se.Status), 1)
	}
	return newExitError(code, name, clean(se.Error()))
}

func printSetup(r *hook.SetupReport) error {
	r.Group.Name, r.Group.Detail = clean(r.Group.Name), clean(r.Group.Detail)
	for i := range r.Triggers {
		r.Triggers[i].Detail = clean(r.Triggers[i].Detail)
	}
	summary := "Setup done."
	switch {
	case r.Failed:
		summary = "Setup is incomplete: fix what failed and run it again."
	case r.DryRun:
		summary = "Dry run: nothing was changed."
	case r.Unconfirmed:
		summary = "Setup is not confirmed: the shared triggers may refuse the events."
	case !r.Changed:
		summary = fmt.Sprintf("Nothing to change: %s is already set up.", r.Agent)
	}
	next := fmt.Sprintf("Next: have %s call `ostra hook %s <event>` from its hooks. Setup does not install them.",
		r.Agent, r.Agent)
	switch {
	case r.Failed:
		next = fmt.Sprintf("Next: run `ostra hook setup %s%s` again once fixed.", r.Agent, clean(r.EndpointFlag))
	case r.Unconfirmed:
		next = "If you have the hit permission on the shared triggers, they work. " + next
	}

	if outFormat == "json" {
		return output.NewJSONFormatter(os.Stdout, flagQuiet).WriteObject(struct {
			*hook.SetupReport
			Complete bool   `json:"complete"`
			Message  string `json:"message"`
			NextStep string `json:"next_step"`
		}{r, !r.Failed && !r.Unconfirmed, summary, next})
	}
	if flagQuiet && !r.Failed && !r.Unconfirmed {
		return nil
	}

	status := func(s string) string { return strings.ReplaceAll(s, "_", " ") }
	rows := [][]string{{"group", r.Group.Name, status(r.Group.Status), r.Group.Detail}}
	for _, t := range r.Triggers {
		rows = append(rows, []string{"trigger", t.Name, status(t.Status), t.Detail})
	}
	key := r.Key.File
	if r.Key.ID != "" {
		key += " (" + r.Key.ID + ")"
	}
	rows = append(rows,
		[]string{"API key", key, status(r.Key.Status), r.Key.Detail},
		[]string{"config", r.Config.File, status(r.Config.Status), strings.Join(r.Config.Fields, ", ")})
	if err := output.NewTableFormatter(os.Stdout).WriteTable([]string{"Item", "Name", "Status", "Detail"}, rows); err != nil {
		return err
	}
	for _, n := range r.Notes {
		fmt.Printf("Note: %s\n", clean(n))
	}
	fmt.Println(summary)
	fmt.Println(next)
	return nil
}

func init() {
	hookSetupCmd.Flags().StringVar(&hookSetupGroup, "group", "", `Group of the triggers ("" for none), remembered in hooks.json`)
	hookSetupCmd.Flags().BoolVar(&hookSetupDryRun, "dry-run", false, "Only read, and say what would be done")
	hookCmd.AddCommand(hookSetupCmd)
}
