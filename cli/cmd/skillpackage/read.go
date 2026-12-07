package skillpackage

import (
	"context"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	sdk "github.com/Tencent/WeKnora/client"
)

type readService interface {
	ReadSkillPackageFile(ctx context.Context, id, path string) (*sdk.SkillPackageFileContent, error)
}

// NewCmdRead builds the command for previewing one file without executing it.
func NewCmdRead(factory *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "read <package-id> <path>",
		Short:   "Preview a package file without executing it",
		Example: `  weknora skill-package read pkg_abc SKILL.md --format text`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runRead(cmd.Context(), format, client, args[0], args[1])
		},
	}
	cmdutil.AddFormatFlag(cmd, "path", "size", "encoding", "content", "media_type", "truncated", "binary")
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor:       "read bounded text from a package-relative path; export for binary or complete content",
		RequiredFlags: []string{"<package-id> (positional)", "<path> (positional)"},
		Output:        "envelope.data is a file preview; inspect binary and truncated before using content",
		Examples:      []string{"weknora skill-package read pkg_abc SKILL.md"},
	})
	return cmd
}

func runRead(ctx context.Context, format *cmdutil.FormatOptions, service readService, id, path string) error {
	file, err := service.ReadSkillPackageFile(ctx, id, path)
	if err != nil {
		return cmdutil.WrapHTTP(err, "read file %q in skill package %s", path, id)
	}
	if format.WantsJSON() {
		return format.Emit(iostreams.IO.Out, file, nil)
	}
	if file.Binary || file.Encoding != "utf-8" {
		_, err := fmt.Fprintf(iostreams.IO.Err, "%q has no text preview; export the ZIP to retrieve it.\n", file.Path)
		return err
	}
	if file.Truncated {
		fmt.Fprintf(iostreams.IO.Err, "Preview of %q is truncated; export the ZIP for the full file.\n", file.Path)
	}
	content := file.Content
	if format.TTY {
		content = strings.Map(func(char rune) rune {
			if unicode.IsControl(char) && char != '\n' && char != '\t' {
				return -1
			}
			return char
		}, content)
	}
	_, err = io.WriteString(iostreams.IO.Out, content)
	return err
}
