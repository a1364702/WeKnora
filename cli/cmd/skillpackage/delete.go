package skillpackage

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
)

const deleteAction = "skill-package.delete"

type deleteOptions struct{ DryRun bool }

type deleteService interface {
	DeleteSkillPackage(ctx context.Context, id string) error
}

// NewCmdDelete builds the confirmation-gated package deletion command.
func NewCmdDelete(factory *cmdutil.Factory) *cobra.Command {
	var options deleteOptions
	cmd := &cobra.Command{
		Use:     "delete <package-id>",
		Short:   "Delete a saved skill package",
		Long:    "Delete a package by ID. Use view first to inspect references and confirm the impact of removing the package.",
		Example: `  weknora skill-package delete pkg_abc --dry-run`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			id := args[0]
			if handled, err := cmdutil.HandleDryRun(cmd, options.DryRun, cmdutil.DryRunPlan{
				Action: deleteAction, Args: map[string]any{"id": id},
			}); handled {
				return err
			}
			yes, _ := cmd.Flags().GetBool("yes")
			retry := cmdutil.BuildRetryArgv(cmd, []string{"weknora", "skill-package", "delete", id}, "profile", "format", "jq")
			if err := cmdutil.ConfirmDestructive(factory.Prompter(), yes, format.WantsJSON(), "delete", "skill package", id, deleteAction, retry); err != nil {
				return err
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runDelete(cmd.Context(), format, client, id)
		},
	}
	cmdutil.AddDryRunFlag(cmd, &options.DryRun)
	cmdutil.AddFormatFlag(cmd, "id", "deleted")
	cmdutil.SetRisk(cmd, deleteAction)
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "permanently delete a workspace package", RequiredFlags: []string{"<package-id> (positional)"},
		Output: "envelope.data is {id, deleted:true}", Examples: []string{"weknora skill-package delete pkg_abc --dry-run"},
		Warnings: []string{confirmationWarning},
	})
	return cmd
}

func runDelete(ctx context.Context, format *cmdutil.FormatOptions, service deleteService, id string) error {
	if err := service.DeleteSkillPackage(ctx, id); err != nil {
		return cmdutil.WrapHTTP(err, "delete skill package %s", id)
	}
	if format.WantsJSON() {
		return format.Emit(iostreams.IO.Out, map[string]any{"id": id, "deleted": true}, nil)
	}
	_, err := fmt.Fprintf(iostreams.IO.Out, "Deleted skill package %q\n", id)
	return err
}
