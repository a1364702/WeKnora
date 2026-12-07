package skillpackage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	sdk "github.com/Tencent/WeKnora/client"
)

const replaceAction = "skill-package.replace"

type importOptions struct {
	ReplaceID string
	DryRun    bool
}

type importService interface {
	ImportSkillPackage(ctx context.Context, filename string, archive io.ReaderAt, size int64, replaceID string) (*sdk.SkillPackage, error)
}

// NewCmdImport builds the ZIP upload command with explicit, confirmed replacement.
func NewCmdImport(factory *cmdutil.Factory) *cobra.Command {
	var options importOptions
	cmd := &cobra.Command{
		Use:   "import <zip-file>",
		Short: "Import a ZIP as a skill package",
		Long:  "Save a ZIP in the current workspace. With --replace-id, confirm replacement of an existing package while keeping its ID.",
		Example: `  weknora skill-package import ./reporting.zip
  weknora skill-package import ./reporting.zip --replace-id pkg_abc --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			plan := cmdutil.DryRunPlan{Action: "skill-package.import", Args: map[string]any{"file": args[0]}}
			options.ReplaceID = strings.TrimSpace(options.ReplaceID)
			if cmd.Flags().Changed("replace-id") {
				if options.ReplaceID == "" {
					return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "--replace-id requires an existing package ID")
				}
				plan.Action = replaceAction
				plan.Args["replace_id"] = options.ReplaceID
			}
			if handled, err := cmdutil.HandleDryRun(cmd, options.DryRun, plan); handled {
				return err
			}
			if options.ReplaceID != "" {
				yes, _ := cmd.Flags().GetBool("yes")
				retry := cmdutil.BuildRetryArgv(cmd, []string{"weknora", "skill-package", "import", args[0]}, "replace-id", "profile", "format", "jq")
				if err := cmdutil.ConfirmDestructive(factory.Prompter(), yes, format.WantsJSON(), "replace", "skill package", options.ReplaceID, replaceAction, retry); err != nil {
					return err
				}
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runImport(cmd.Context(), options, format, client, args[0])
		},
	}
	cmd.Flags().StringVar(&options.ReplaceID, "replace-id", "", "Replace the package with this ID (requires confirmation)")
	cmdutil.AddDryRunFlag(cmd, &options.DryRun)
	cmdutil.AddFormatFlag(cmd, packageFields...)
	cmdutil.SetRisk(cmd, replaceAction)
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "import a local ZIP into workspace storage", RequiredFlags: []string{"<zip-file> (positional)"},
		Output: "envelope.data is the imported package object", Examples: []string{"weknora skill-package import ./reporting.zip"},
		Warnings: []string{"--replace-id overwrites a package. " + confirmationWarning},
	})
	return cmd
}

func runImport(ctx context.Context, options importOptions, format *cmdutil.FormatOptions, service importService, source string) error {
	info, err := os.Stat(source)
	if err != nil {
		return cmdutil.Wrapf(cmdutil.CodeLocalFileIO, err, "read ZIP file %q", source)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "import requires a nonempty regular ZIP file")
	}
	archive, err := os.Open(source)
	if err != nil {
		return cmdutil.Wrapf(cmdutil.CodeLocalFileIO, err, "open ZIP file %q", source)
	}
	defer archive.Close()
	pack, err := service.ImportSkillPackage(ctx, filepath.Base(source), archive, info.Size(), options.ReplaceID)
	if err != nil {
		return cmdutil.WrapHTTP(err, "import skill package")
	}
	return emitPackage(format, pack)
}
