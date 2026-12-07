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

type filesService interface {
	ListSkillPackageFiles(ctx context.Context, id string) ([]sdk.SkillPackageFile, error)
}

// NewCmdFiles builds the command for enumerating package-relative paths.
func NewCmdFiles(factory *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "files <package-id>",
		Short:   "List files and sizes in a skill package",
		Example: `  weknora skill-package files pkg_abc`,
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
			return runFiles(cmd.Context(), format, client, args[0])
		},
	}
	cmdutil.AddFormatFlag(cmd, "path", "size")
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "list the paths inside a saved package", RequiredFlags: []string{"<package-id> (positional)"},
		Output: "envelope.data is an array of {path, size} objects", Examples: []string{"weknora skill-package files pkg_abc"},
	})
	return cmd
}

func runFiles(ctx context.Context, format *cmdutil.FormatOptions, service filesService, id string) error {
	files, err := service.ListSkillPackageFiles(ctx, id)
	if err != nil {
		return cmdutil.WrapHTTP(err, "list files in skill package %s", id)
	}
	if format.WantsJSON() {
		count := len(files)
		return format.Emit(iostreams.IO.Out, files, &output.Meta{Count: &count})
	}
	for _, file := range files {
		if _, err := fmt.Fprintf(iostreams.IO.Out, "%q\t%d\n", file.Path, file.Size); err != nil {
			return err
		}
	}
	return nil
}
