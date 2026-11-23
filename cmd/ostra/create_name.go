package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

// bindCreateName is the PreRunE of a create command that takes its name as an
// optional positional argument. It copies the argument into --name, so the
// required-flag check cobra runs next is the one --name alone always had: with
// neither given, the message and exit code are unchanged. Giving both is fine
// when they agree.
func bindCreateName(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	f := cmd.Flags().Lookup("name")
	if f.Changed && f.Value.String() != args[0] {
		return fmt.Errorf("the name is given twice with different values (%q and --name %q)", args[0], f.Value.String())
	}
	return cmd.Flags().Set("name", args[0])
}
