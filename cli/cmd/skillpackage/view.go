package skillpackage

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	sdk "github.com/Tencent/WeKnora/client"
)

type viewService interface {
	GetSkillPackage(ctx context.Context, id string) (*sdk.SkillPackage, error)
}

// NewCmdView builds the command for examining package metadata and references.
func NewCmdView(factory *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "view <package-id>",
		Short:   "Show skill package metadata, revision, and references",
		Example: `  weknora skill-package view pkg_abc`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runView(cmd.Context(), format, client, args[0])
		},
	}
	cmdutil.AddFormatFlag(cmd, packageFields...)
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "inspect a package, its revision, and related knowledge bases or documents", RequiredFlags: []string{"<package-id> (positional)"},
		Output: "envelope.data is the package object", Examples: []string{"weknora skill-package view pkg_abc"},
	})
	return cmd
}

func runView(ctx context.Context, format *cmdutil.FormatOptions, service viewService, id string) error {
	pack, err := service.GetSkillPackage(ctx, id)
	if err != nil {
		return cmdutil.WrapHTTP(err, "view skill package %s", id)
	}
	return emitPackage(format, pack)
}
