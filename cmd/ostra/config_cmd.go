package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/config"
	"github.com/ostrakon-app/ostrakon/api/internal/cli/output"
)

// isConfigWrite reports whether cmd is `config set` or `config unset`.
func isConfigWrite(cmd *cobra.Command) bool {
	return cmd == configSetCmd || cmd == configUnsetCmd
}

// editFileConfig applies one change to the config as stored on disk and saves
// it. It never sees env or flag overrides, so they cannot leak into the file.
func editFileConfig(change func(*config.Config) error) error {
	fileCfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := change(fileCfg); err != nil {
		return err
	}
	return fileCfg.Save()
}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage ostra configuration",
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a config value",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return editFileConfig(func(c *config.Config) error { return c.Set(args[0], args[1]) })
	},
}

var configUnsetCmd = &cobra.Command{
	Use:   "unset <key>",
	Short: "Remove an alias (alias.<slug>) or reset a key to its default",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return editFileConfig(func(c *config.Config) error { return c.Unset(args[0]) })
	},
}

var configGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get a config value",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		val, err := cfg.Get(args[0])
		if err != nil {
			return err
		}
		fmt.Println(val)
		return nil
	},
}

var configListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all config values",
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		entries := cfg.List()

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			m := make(map[string]string, len(entries))
			for _, e := range entries {
				m[e.Key] = e.Value
			}
			return f.WriteObject(m)
		case "csv":
			f := output.NewCSVFormatter(os.Stdout)
			rows := make([][]string, len(entries))
			for i, e := range entries {
				rows[i] = []string{e.Key, e.Value}
			}
			return f.WriteTable([]string{"Key", "Value"}, rows)
		default:
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(entries))
			for i, e := range entries {
				rows[i] = []string{e.Key, e.Value}
			}
			return f.WriteTable([]string{"Key", "Value"}, rows)
		}
	},
}

func init() {
	configCmd.AddCommand(configSetCmd, configUnsetCmd, configGetCmd, configListCmd)
	rootCmd.AddCommand(configCmd)
}
