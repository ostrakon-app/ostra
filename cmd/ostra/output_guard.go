package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

const (
	// outputCSVKey is the command annotation key that declares a command can
	// render CSV output. Commands without it reject a resolved csv format
	// instead of silently degrading to table output.
	outputCSVKey = "ostra.output.csv"
	// outputCSVSupported marks a command whose output is tabular (list, stats,
	// or usage) and therefore meaningful as CSV.
	outputCSVSupported = "supported"
)

// checkCSVSupport returns an error when the resolved output format is csv but
// cmd does not declare CSV support. CSV only makes sense for tabular commands;
// scalar commands fail loudly rather than pretending the flag was honored.
func checkCSVSupport(cmd *cobra.Command, format string) error {
	if format == "csv" && cmd.Annotations[outputCSVKey] != outputCSVSupported {
		return fmt.Errorf("csv output is not supported for this command")
	}
	return nil
}
