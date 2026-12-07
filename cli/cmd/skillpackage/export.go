package skillpackage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
)

type exportOptions struct {
	Output string
	DryRun bool
}

type exportService interface {
	OpenSkillPackageArchive(ctx context.Context, id string) (io.ReadCloser, error)
}

// NewCmdExport builds the command for retrieving an intact ZIP without unpacking it.
func NewCmdExport(factory *cmdutil.Factory) *cobra.Command {
	var options exportOptions
	cmd := &cobra.Command{
		Use:     "export <package-id>",
		Short:   "Export a skill package as a ZIP",
		Long:    "Save a ZIP to a new file or use --output - for raw bytes on stdout. Existing files are never overwritten.",
		Example: `  weknora skill-package export pkg_abc --output reporting.zip`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := outputOptions(cmd)
			if err != nil {
				return err
			}
			if options.Output == "" {
				return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "--output requires a destination file or - for stdout")
			}
			id := args[0]
			if handled, err := cmdutil.HandleDryRun(cmd, options.DryRun, cmdutil.DryRunPlan{
				Action: "skill-package.export", Args: map[string]any{"id": id, "output": options.Output},
			}); handled {
				return err
			}
			if options.Output == "-" && format.JQ != "" {
				return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, "--jq cannot filter raw ZIP output; pass --output FILE")
			}
			client, err := factory.Client()
			if err != nil {
				return err
			}
			return runExport(cmd.Context(), options, format, client, id)
		},
	}
	cmd.Flags().StringVarP(&options.Output, "output", "O", "", `New ZIP file path, or "-" for raw stdout`)
	_ = cmd.MarkFlagRequired("output")
	cmdutil.AddDryRunFlag(cmd, &options.DryRun)
	cmdutil.AddFormatFlag(cmd, "path", "bytes")
	cmdutil.SetAgentHelp(cmd, cmdutil.AgentHelp{
		UsedFor: "retrieve the original archive without extracting it", RequiredFlags: []string{"<package-id> (positional)", "--output"},
		Output: "envelope.data is {path, bytes}; --output - emits raw ZIP instead", Examples: []string{"weknora skill-package export pkg_abc -O ./reporting.zip"},
	})
	return cmd
}

func runExport(ctx context.Context, options exportOptions, format *cmdutil.FormatOptions, service exportService, id string) error {
	body, err := service.OpenSkillPackageArchive(ctx, id)
	if err != nil {
		return cmdutil.WrapHTTP(err, "export skill package %s", id)
	}
	defer body.Close()
	if options.Output == "-" {
		_, err := io.Copy(iostreams.IO.Out, body)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return cmdutil.Wrapf(cmdutil.CodeNetworkError, err, "incomplete ZIP download")
		}
		return err
	}
	destination, err := os.OpenFile(options.Output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return cmdutil.NewError(cmdutil.CodeInputInvalidArgument, fmt.Sprintf("output file %q already exists", options.Output)).WithHint("pass a new destination with --output")
	}
	if err != nil {
		return cmdutil.Wrapf(cmdutil.CodeLocalFileIO, err, "create ZIP file %q", options.Output)
	}
	count, copyErr := io.Copy(destination, body)
	closeErr := destination.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		_ = os.Remove(options.Output)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return cmdutil.Wrapf(cmdutil.CodeNetworkError, err, "incomplete ZIP download")
		}
		return cmdutil.Wrapf(cmdutil.CodeLocalFileIO, err, "save ZIP file %q", options.Output)
	}
	if format.WantsJSON() {
		return format.Emit(iostreams.IO.Out, map[string]any{"path": options.Output, "bytes": count}, nil)
	}
	_, err = fmt.Fprintf(iostreams.IO.Err, "Saved %q\n", options.Output)
	return err
}
