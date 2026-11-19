package main

import "github.com/spf13/cobra"

// buildStringPatch returns tri-state info for a string flag.
// changed=false means flag was not passed (omit from JSON).
// changed=true, isNull=true means flag was set to "" (send null).
// changed=true, isNull=false means flag was set to a value.
func buildStringPatch(cmd *cobra.Command, flagName string) (changed bool, isNull bool, value string) {
	if !cmd.Flags().Changed(flagName) {
		return false, false, ""
	}
	val, _ := cmd.Flags().GetString(flagName)
	if val == "" {
		return true, true, ""
	}
	return true, false, val
}

// patchBody builds a map[string]interface{} for PATCH requests,
// handling the tri-state correctly for JSON serialization.
type patchBody map[string]interface{}

// SetString adds a string field with tri-state PATCH semantics.
// Flag present with value → set. Flag present empty → null. Flag absent → omit.
func (p patchBody) SetString(cmd *cobra.Command, flagName, jsonKey string) {
	changed, isNull, value := buildStringPatch(cmd, flagName)
	if !changed {
		return
	}
	if isNull {
		p[jsonKey] = nil
	} else {
		p[jsonKey] = value
	}
}

// SetStringDirect adds a string field if the flag was changed (no null support).
func (p patchBody) SetStringDirect(cmd *cobra.Command, flagName, jsonKey string) {
	if !cmd.Flags().Changed(flagName) {
		return
	}
	val, _ := cmd.Flags().GetString(flagName)
	p[jsonKey] = val
}
