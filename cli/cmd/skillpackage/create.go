package skillpackage

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	sdk "github.com/Tencent/WeKnora/client"
)

type createOptions struct {
	Files  []string
	DryRun bool
}

type createService interface {
	CreateSkillPackage(ctx context.Context, files map[string]string) (*sdk.SkillPackage, error)
}

// NewCmdCreate builds the command for saving UTF-8 files as a new package.
func NewCmdCreate(factory *cmdutil.Factory) *cobra.Command {
	var options createOptions
	cmd := &cobra.Command{
		Use:     "create",
		Short:   "Create a skill package from local text files",
		Long:    "Save UTF-8 files under their package-relative paths. Include SKILL.md at the package root. Use import for ZIP archives.",
		Example: `  weknora skill-package create --file SKILL.md=./SKILL.md --file docs/guide.md=./guide.md`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			sources, err := parseFileSources(options.Files)
			if err != nil {
				return err
			}
			if _, ok := sources["SKILL.md"]; !ok {
				return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "create requires a root SKILL.md; pass --file SKILL.md=<local-file>")
			}
			if handled, err := cmdutil.HandleDryRun(cmd, options.DryRun, cmdutil.DryRunPlan{
				Action: "skill-package.create", Args: map[string]any{"files": sources},
			}); handled {
				return err
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runCreate(cmd.Context(), sources, format, client)
		},
	}
	cmd.Flags().StringArrayVar(&options.Files, "file", nil, "Package path and local UTF-8 source as path=local-file (repeatable)")
	_ = cmd.MarkFlagRequired("file")
	cmdutil.AddDryRunFlag(cmd, &options.DryRun)
	cmdutil.AddFormatFlag(cmd, packageFields...)
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "save a new workspace package from UTF-8 files", RequiredFlags: []string{"--file SKILL.md=<local-file>"},
		Output: "envelope.data is the saved package object", Examples: []string{"weknora skill-package create --file SKILL.md=./SKILL.md"},
	})
	return cmd
}

func runCreate(ctx context.Context, sources map[string]string, format *cmdutil.FormatOptions, service createService) error {
	files, err := readTextFiles(sources)
	if err != nil {
		return err
	}
	pack, err := service.CreateSkillPackage(ctx, files)
	if err != nil {
		return cmdutil.WrapHTTP(err, "create skill package")
	}
	return emitPackage(format, pack)
}

func parseFileSources(inputs []string) (map[string]string, error) {
	sources := make(map[string]string, len(inputs))
	for _, input := range inputs {
		path, source, ok := strings.Cut(input, "=")
		if !ok || strings.TrimSpace(path) == "" || source == "" {
			return nil, cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "--file requires package-path=local-file")
		}
		if _, exists := sources[path]; exists {
			return nil, cmdutil.NewError(cmdutil.CodeInputInvalidArgument, fmt.Sprintf("--file repeats package path %q", path))
		}
		sources[path] = source
	}
	return sources, nil
}

func readTextFiles(sources map[string]string) (map[string]string, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	files := make(map[string]string, len(sources))
	for path, source := range sources {
		content, err := os.ReadFile(source)
		if err != nil {
			return nil, cmdutil.Wrapf(cmdutil.CodeLocalFileIO, err, "read local file %q for %q", source, path)
		}
		if !utf8.Valid(content) {
			return nil, cmdutil.NewError(cmdutil.CodeInputInvalidArgument, fmt.Sprintf("%q is not UTF-8 text; use ZIP import for binary files", source))
		}
		files[path] = string(content)
	}
	return files, nil
}
