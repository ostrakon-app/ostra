package main

import (
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/config"
	"github.com/ostrakon-app/ostra/internal/faillog"
	"github.com/ostrakon-app/ostra/internal/hook"
)

var hookDeliver bool

// newHookRunner builds the runner of `ostra hook`. The delivery runs in a
// detached copy of this binary, the job on its stdin.
func newHookRunner() *hook.Runner {
	return &hook.Runner{
		UserAgent: userAgentString(),
		Spawn: func(job []byte) error {
			return detachFn(detachSpec{Args: []string{"hook", "--deliver"}, Payload: job})
		},
	}
}

var hookCmd = &cobra.Command{
	Use:   "hook <agent> <event>",
	Short: "Send the telemetry of a coding agent hook",
	Long: `Read the JSON payload of a coding agent hook on stdin and send the matching
Ostrakon event. Meant to be called by the agent, not by hand. Agents: codex.

The hook always exits 0 and prints nothing, except the warning the agent can
show at session start. The network work runs in a detached process.

It is configured by hooks.json in the ostra config directory, with its own API
key: it never uses the login session nor the API key of the other commands, and
ignores the global flags. ` + "`ostra hook setup <agent>`" + ` creates that configuration.`,
	Args: cobra.ArbitraryArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		// A hook prints nothing of its own, the config migration notice included.
		notice := config.Notice
		config.Notice = io.Discard
		defer func() { config.Notice = notice }()

		switch {
		case hookDeliver:
			newHookRunner().Deliver(stdin)
		case len(args) == 2:
			newHookRunner().Handle(args[0], args[1], stdin, os.Stdout)
		}
		return nil
	},
}

func init() {
	hookCmd.Flags().BoolVar(&hookDeliver, "deliver", false, "internal: send the job read from stdin")
	_ = hookCmd.Flags().MarkHidden("deliver")
	rootCmd.AddCommand(hookCmd)
}

// agentHook reports whether the command line calls `ostra hook` as an agent
// does, even when cobra cannot parse it. `ostra hook setup` is not one of those.
func agentHook(args []string) bool {
	hook := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if hook {
				return a != "setup"
			}
			if a != "hook" {
				return false
			}
			hook = true
			continue
		}
		switch a {
		case "-o", "--output", "--api-key", "--api-key-file", "--endpoint", "--timeout", "--connect-timeout", "--group":
			i++
		}
	}
	return hook
}

// logAgentHookFailure records a command line or a crash of `ostra hook`. The
// message is not the raw error, which could quote a flag value.
func logAgentHookFailure(what string) {
	_ = faillog.AppendWithin(faillog.DefaultPath(), config.DefaultFailLogMaxLines, "-", "hook: "+what, hook.LogWait)
}
