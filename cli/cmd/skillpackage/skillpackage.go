// Package skillpackage manages saved workspace packages independently of sandbox installs.
package skillpackage

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	sdk "github.com/Tencent/WeKnora/client"
)

var packageFields = []string{"id", "name", "description", "version", "revision", "updated_at", "references"}

const confirmationWarning = "Never add -y without explicit user approval for this operation."

// NewCmd registers the workspace package commands without resolving credentials or a knowledge base.
func NewCmd(factory *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{Use: "skill-package", Short: "Manage saved skill packages in the current workspace"}
	cmd.AddCommand(NewCmdList(factory), NewCmdView(factory), NewCmdFiles(factory), NewCmdRead(factory),
		NewCmdCreate(factory), NewCmdUpdate(factory), NewCmdImport(factory), NewCmdExport(factory), NewCmdDelete(factory))
	return cmd
}

func outputOptions(cmd *cobra.Command) (*cmdutil.FormatOptions, error) {
	options, err := cmdutil.CheckFormatFlag(cmd)
	if err != nil {
		return nil, err
	}
	options.ResolveDefault(iostreams.IO.IsStdoutTTY())
	return options, nil
}

func emitPackage(options *cmdutil.FormatOptions, pack *sdk.SkillPackage) error {
	if options.WantsJSON() {
		return options.Emit(iostreams.IO.Out, pack, nil)
	}
	var summary strings.Builder
	fmt.Fprintf(&summary, "ID: %q\nName: %q\nRevision: %d\n", pack.ID, pack.Name, pack.Revision)
	if pack.Version != "" {
		fmt.Fprintf(&summary, "Version: %q\n", pack.Version)
	}
	if pack.Description != "" {
		fmt.Fprintf(&summary, "Description: %q\n", pack.Description)
	}
	if !pack.UpdatedAt.IsZero() {
		fmt.Fprintf(&summary, "Updated: %s\n", pack.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"))
	}
	for _, reference := range pack.References {
		fmt.Fprintf(&summary, "Reference: %q (%q)", reference.KnowledgeBaseName, reference.KnowledgeBaseID)
		if reference.DocumentID != "" {
			fmt.Fprintf(&summary, " / %q (%q)", reference.DocumentName, reference.DocumentID)
		}
		fmt.Fprintf(&summary, " [%q]\n", reference.Source)
	}
	_, err := fmt.Fprint(iostreams.IO.Out, summary.String())
	return err
}
