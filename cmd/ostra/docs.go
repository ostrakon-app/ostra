package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"
)

var docsDir string

// docsCmd writes the command reference the docs site builds from. It is a
// release tool, not a user feature, so it stays out of the help.
var docsCmd = &cobra.Command{
	Use:    "docs",
	Short:  "Generate the Markdown command reference",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if docsDir == "" {
			return newExitError(2, "missing_dir", "--dir is required: pass the directory to write the Markdown pages to")
		}
		if err := os.MkdirAll(docsDir, 0o755); err != nil {
			return fmt.Errorf("create docs dir: %w", err)
		}
		return genDocs(cmd.Root(), docsDir)
	},
}

func init() {
	docsCmd.Flags().StringVar(&docsDir, "dir", "", "Directory to write the Markdown pages to (required)")
	rootCmd.AddCommand(docsCmd)
}

// genDocs writes one ostra_<cmd>_<sub>.md page per visible command under root.
// Output is deterministic: no date, children sorted by name. Hidden commands
// (docs) and the generated completion command get no page and no link.
func genDocs(root *cobra.Command, dir string) error {
	// The completion command is created lazily by Execute and is visible, but
	// it is shell plumbing: hide it for the run so cobra skips it everywhere.
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		if c.Name() == "completion" && !c.Hidden {
			c.Hidden = true
			defer func() { c.Hidden = false }()
		}
	}
	return writeDocs(root, dir)
}

func writeDocs(cmd *cobra.Command, dir string) error {
	for _, c := range cmd.Commands() {
		if !c.IsAvailableCommand() || c.IsAdditionalHelpTopicCommand() {
			continue
		}
		if err := writeDocs(c, dir); err != nil {
			return err
		}
	}

	cmd.DisableAutoGenTag = true
	var sb strings.Builder
	fmt.Fprintf(&sb, "---\ntitle: %q\ndescription: %q\n---\n\n", cmd.CommandPath(), cmd.Short)
	if err := doc.GenMarkdownCustom(cmd, &sb, docLink); err != nil {
		return fmt.Errorf("generate %s: %w", cmd.CommandPath(), err)
	}
	name := strings.ReplaceAll(cmd.CommandPath(), " ", "_") + ".md"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(sb.String()), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// docLink keeps cobra's relative link as is: a sibling file name, no path.
func docLink(s string) string { return s }
