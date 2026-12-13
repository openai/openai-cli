// Package files owns handwritten file workflows and their result presentation.
package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

type fileCommandKey struct{}
type fileInvocationKey struct{}

type fileInvocation struct {
	display     string
	executable  string
	goRun       bool
	goRunDir    string
	requestArgs []string
	omitHint    bool
}

const (
	fileUploadCommand = "upload"
	fileGetCommand    = "get"
	fileRetention     = "Unless you set --expires-after, batch files expire after 30 days and other files stay until deleted."
)

// Configure extends task routes after cloning so compatibility commands keep their output.
func Configure(root *cli.Command) {
	configurePurposeValidation(root)
	// Generated create operations use the first description sentence in ordinary help.
	for _, name := range []string{"files", "uploads"} {
		if resource := root.Command(name); resource != nil {
			if create := resource.Command("create"); create != nil && !strings.HasPrefix(create.Description, fileRetention) {
				create.Description = strings.TrimSpace(fileRetention + "\n\n" + create.Description)
			}
		}
	}
	files := root.Command("files")
	if files == nil {
		return
	}
	files.Usage = "Upload, inspect, and download files."
	files.Description = "Use upload for a local file, get for metadata, and download for contents.\nExisting create, retrieve, and content commands remain available."
	if files.Metadata == nil {
		files.Metadata = map[string]any{}
	}
	files.Metadata["help-content"] = clihelp.Content{
		Description: files.Description,
		InputNote: "For restricted keys, check permissions on both the key and your project role. " +
			"Uploads require Files Write. Listing, inspecting, and downloading files require Files Read.",
		Examples: []clihelp.Example{
			{Description: "Upload a file for Batch:", Command: `files upload "sample file.jsonl" --purpose batch`},
			{Description: "Inspect its metadata with the returned ID in place of file-example:", Command: `files get file-example`},
			{Description: "Save its contents using the same file ID:", Command: `files download file-example --output "downloaded copy.txt"`},
		},
	}
	if upload := files.Command("upload"); upload != nil {
		if upload.Metadata == nil {
			upload.Metadata = map[string]any{}
		}
		upload.Metadata["completion-positional-file"] = "file"
		upload.Usage = "Upload a local file with an explicit purpose, such as a JSONL file for a future batch job."
		upload.UsageText = "openai files upload [PATH | --file PATH] --purpose PURPOSE [options]"
		upload.Description = "Pass a plain local path. Paths with spaces need quotes.\nA leading @ is part of the filename; do not add @ to a plain path.\nUse --purpose PURPOSE -- -name for a filename starting with a dash.\nThe API validates file types and purposes. Upload success does not mean processing is complete."
		upload.Metadata["help-content"] = clihelp.Content{
			CompactNote: "Use PATH or --file PATH and set --purpose explicitly. A leading @ is part of the filename. " +
				"Piped JSON/YAML accepts file and purpose. " + fileRetention,
			InputNote: "A path is required: use PATH or --file PATH. Choose --purpose explicitly. " +
				"The existing piped JSON/YAML keys are file and purpose.",
			Description: upload.Description,
			Examples: []clihelp.Example{
				{Description: "Upload a local file:", Command: `files upload "upload space.txt" --purpose user_data`},
			},
		}
		upload.Arguments = []cli.Argument{&cli.StringArgs{Name: "path", Max: 1}}
		next := upload.Action
		upload.Action = func(ctx context.Context, command *cli.Command) error {
			if command.Args().Present() {
				return fmt.Errorf("Unexpected extra arguments: %v", command.Args().Slice())
			}
			if paths := command.StringArgs("path"); len(paths) != 0 {
				if command.IsSet("file") {
					return errors.New("Use either a positional upload path or --file, not both.")
				}
				if paths[0] == "" {
					return errors.New("The upload path must not be empty.")
				}
				if err := command.Set("file", paths[0]); err != nil {
					return err
				}
			}
			invocation := fileInvocation{display: clihelp.DisplayInvocation(command.Root())}
			invocation.requestArgs, invocation.omitHint = requestconfig.NextCommandOptions(command.Root())
			invocation.goRun = invocation.display == "go run ./cmd/"+command.Root().Name
			if len(os.Args) > 0 {
				invocation.executable = os.Args[0]
				if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != command.Root().Name ||
					strings.IndexFunc(os.Args[0], unicode.IsControl) >= 0 {
					invocation.display = os.Args[0]
					invocation.goRun = false
				}
			}
			if invocation.goRun {
				var err error
				invocation.goRunDir, err = os.Getwd()
				invocation.omitHint = invocation.omitHint || err != nil
			}
			ctx = context.WithValue(ctx, fileInvocationKey{}, invocation)
			return next(context.WithValue(ctx, fileCommandKey{}, fileUploadCommand), command)
		}
	}
	for _, route := range []struct{ name, source, usage, example string }{
		{"get", "retrieve", "Inspect file metadata.", "files get file-example"},
		{"download", "content", "Download file contents to a path or stdout.", `files download file-example --output "downloaded copy.txt"`},
	} {
		if files.Command(route.name) != nil {
			continue
		}
		source := files.Command(route.source)
		if source == nil {
			continue
		}
		command := localcommands.CloneResourceCommand(source)
		command.Name, command.Aliases, command.Hidden = route.name, nil, false
		command.Usage = route.usage
		if route.name == fileGetCommand {
			command.Description = "Show metadata for a file. Use files download to retrieve its contents."
			next := command.Action
			command.Action = func(ctx context.Context, command *cli.Command) error {
				return next(context.WithValue(ctx, fileCommandKey{}, fileGetCommand), command)
			}
		} else {
			command.Description = "Use --output PATH to save the contents, or redirect stdout to a file. The CLI overwrites an existing file at PATH.\n" +
				"Use --output - to force stdout. In a terminal, the CLI displays text and saves binary files by default."
		}
		if command.Metadata == nil {
			command.Metadata = map[string]any{}
		}
		command.Metadata["help-content"] = clihelp.Content{
			Description: command.Description,
			Examples:    []clihelp.Example{{Description: route.usage, Command: route.example}},
		}
		files.Commands = append(files.Commands, command)
		localcommands.MarkCompatibilityCommand(source)
	}
	const (
		read     = "Your API key and project role need Files Read."
		write    = "Your API key and project role need Files Write."
		download = read + " The API does not allow downloads of user_data files."
	)
	for _, action := range []struct {
		name   string
		rank   int
		access string
	}{
		{"upload", 10, write},
		{"get", 20, read},
		{"download", 30, download},
		{"create", 0, write},
		{"retrieve", 0, read},
		{"content", 0, download},
		{"list", 0, read},
		{"delete", 0, "Your API key and project role must allow file deletion."},
	} {
		if command := files.Command(action.name); command != nil {
			if command.Metadata == nil {
				command.Metadata = map[string]any{}
			}
			if action.rank != 0 {
				command.Metadata["help-command-rank"] = action.rank
			}
			command.Metadata["help-permission-note"] = action.access
		}
	}
}
