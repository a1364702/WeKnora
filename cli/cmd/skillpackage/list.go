package skillpackage

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	"github.com/Tencent/WeKnora/cli/internal/output"
	sdk "github.com/Tencent/WeKnora/client"
)

type listOptions struct{ Query string }

type listService interface {
	ListSkillPackages(ctx context.Context, query string) ([]sdk.SkillPackage, error)
}

// NewCmdList builds the workspace package search command.
func NewCmdList(factory *cmdutil.Factory) *cobra.Command {
	var options listOptions
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List or search saved skill packages",
		Example: `  weknora skill-package list --query reporting`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runList(cmd.Context(), options, format, client)
		},
	}
	cmd.Flags().StringVar(&options.Query, "query", "", "Search package names and descriptions")
	cmdutil.AddFormatFlag(cmd, packageFields...)
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "list packages in the credential's current workspace", Output: "envelope.data is an array of packages; envelope.meta.count is the item count",
		Examples: []string{"weknora skill-package list --query reporting"},
	})
	return cmd
}

func runList(ctx context.Context, options listOptions, format *cmdutil.FormatOptions, service listService) error {
	packages, err := service.ListSkillPackages(ctx, options.Query)
	if err != nil {
		return cmdutil.WrapHTTP(err, "list skill packages")
	}
	if format.WantsJSON() {
		count := len(packages)
		return format.Emit(iostreams.IO.Out, packages, &output.Meta{Count: &count})
	}
	for _, pack := range packages {
		if _, err := fmt.Fprintf(iostreams.IO.Out, "%q\t%q\t%q\t%d\t%q\n", pack.ID, pack.Name, pack.Version, pack.Revision, pack.Description); err != nil {
			return err
		}
	}
	return nil
}
