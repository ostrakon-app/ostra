package main

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

// Every command that resolves aliases says so in its usage line.
func TestTriggerUsageNamesTheAlias(t *testing.T) {
	for _, c := range []*cobra.Command{triggersGetCmd, triggersUpdateCmd, triggersDeleteCmd, triggersMetadataCmd,
		eventsListCmd, eventsStatsCmd, eventsSendCmd} {
		assert.Contains(t, c.Use, "<trigger-or-alias>", c.CommandPath())
	}
}
