package skillpackage

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	sdk "github.com/Tencent/WeKnora/client"
)

const updateAction = "skill-package.update"

type updateOptions struct {
	Files       []string
	DeleteFiles []string
	Revision    int64
	DryRun      bool
}

type updateService interface {
	UpdateSkillPackage(ctx context.Context, id string, update sdk.SkillPackageUpdate) (*sdk.SkillPackage, error)
}

// NewCmdUpdate builds a revision-guarded package edit that confirms file changes.
func NewCmdUpdate(factory *cmdutil.Factory) *cobra.Command {
	var options updateOptions
	cmd := &cobra.Command{
		Use:     "update <package-id>",
		Short:   "Update or delete files at a known package revision",
		Long:    "Add or replace text files and remove paths. Use the revision from view to avoid overwriting newer changes.",
		Example: `  weknora skill-package update pkg_abc --revision 2 --file SKILL.md=./SKILL.md --delete-file docs/old.md --dry-run`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			if options.Revision < 0 {
				return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "--revision must be nonnegative; get the current revision with skill-package view")
			}
			if len(options.Files) == 0 && len(options.DeleteFiles) == 0 {
				return cmdutil.NewError(cmdutil.CodeInputMissingFlag, "update requires --file, --delete-file, or both")
			}
			sources, err := parseFileSources(options.Files)
			if err != nil {
				return err
			}
			for _, path := range options.DeleteFiles {
				if strings.TrimSpace(path) == "" {
					return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "--delete-file requires a package-relative path")
				}
				if _, exists := sources[path]; exists {
					return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, fmt.Sprintf("cannot update and delete %q in the same request", path))
				}
			}
			id := args[0]
			plan := map[string]any{"id": id, "revision": options.Revision}
			if len(sources) > 0 {
				plan["files"] = sources
			}
			if len(options.DeleteFiles) > 0 {
				plan["delete_files"] = options.DeleteFiles
			}
			if handled, err := cmdutil.HandleDryRun(cmd, options.DryRun, cmdutil.DryRunPlan{Action: updateAction, Args: plan}); handled {
				return err
			}
			yes, _ := cmd.Flags().GetBool("yes")
			retry := cmdutil.BuildRetryArgv(cmd, []string{"weknora", "skill-package", "update", id}, "revision", "file", "delete-file", "profile", "format", "jq")
			if err := cmdutil.ConfirmDestructive(factory.Prompter(), yes, format.WantsJSON(), "update files in", "skill package", id, updateAction, retry); err != nil {
				return err
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runUpdate(cmd.Context(), options, sources, format, client, id)
		},
	}
	cmd.Flags().Int64Var(&options.Revision, "revision", 0, "Expected package revision from skill-package view")
	_ = cmd.MarkFlagRequired("revision")
	cmd.Flags().StringArrayVar(&options.Files, "file", nil, "Add or replace a file as package-path=local-file (repeatable)")
	cmd.Flags().StringArrayVar(&options.DeleteFiles, "delete-file", nil, "Remove a package-relative path (repeatable)")
	cmdutil.AddDryRunFlag(cmd, &options.DryRun)
	cmdutil.AddFormatFlag(cmd, packageFields...)
	cmdutil.SetRisk(cmd, updateAction)
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor:       "patch an existing package with an expected revision",
		RequiredFlags: []string{"<package-id> (positional)", "--revision", "--file or --delete-file (at least one)"},
		Output:        "envelope.data is the updated package object", Warnings: []string{confirmationWarning},
		Examples: []string{"weknora skill-package update pkg_abc --revision 2 --file SKILL.md=./SKILL.md --dry-run"},
	})
	return cmd
}

func runUpdate(ctx context.Context, options updateOptions, sources map[string]string, format *cmdutil.FormatOptions, service updateService, id string) error {
	files, err := readTextFiles(sources)
	if err != nil {
		return err
	}
	pack, err := service.UpdateSkillPackage(ctx, id, sdk.SkillPackageUpdate{Revision: options.Revision, Files: files, DeleteFiles: options.DeleteFiles})
	if err != nil {
		wrapped := cmdutil.WrapHTTP(err, "update skill package %s", id)
		if wrapped.Code == cmdutil.CodeResourceAlreadyExists {
			wrapped.WithHint("review the current revision with `weknora skill-package view` and check for name conflicts before retrying")
		}
		return wrapped
	}
	return emitPackage(format, pack)
}
