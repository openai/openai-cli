package vectorstores

import (
	"context"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-go/v4"
	"github.com/urfave/cli/v3"
)

// Options keeps shared request configuration and safe error wording in assembly.
type Options struct {
	NewService   func(context.Context, *cli.Command) (Service, error)
	ErrorMessage func(error) string
	WriteStore   func(context.Context, *cli.Command, *openai.VectorStore) error
}

type workspaceStart struct {
	fullScreen bool
	store      *openai.VectorStore
}

type workspaceCommand struct {
	options  Options
	terminal func(*cli.Command) (*os.File, *os.File, bool)
	run      func(context.Context, Service, func(error) string, *os.File, *os.File, workspaceStart) error
}

// Configure adds the interactive workspace without replacing generated operations.
func Configure(root *cli.Command, options Options) {
	if group := root.Command("vector-stores"); group != nil && group.Command("duplicate") == nil && options.NewService != nil && options.WriteStore != nil {
		group.Commands = append(group.Commands, duplicateCommand(options))
	}
	workspaceCommand{options: options, terminal: workspaceTerminal, run: runWorkspace}.configure(root)
}

func (w workspaceCommand) configure(root *cli.Command) {
	group := root.Command("vector-stores")
	if group == nil || group.Command("manage") != nil {
		return
	}
	group.Commands = append(group.Commands, &cli.Command{
		Name: "manage", Usage: "Create vector stores, upload files, and search interactively",
		ArgsUsage: "[VECTOR_STORE_ID]",
		Description: "Press / to filter stores, c to copy the ID, r to rename, or d to duplicate. " +
			"Open a store by ID or use --name for an exact match. " +
			"The workspace needs terminal input and output. " +
			"Existing vector-store commands remain available for scripts and structured output.",
		HideHelpCommand: true,
		Flags: []cli.Flag{
			NameFlag(false),
			&cli.BoolFlag{Name: "full-screen", Usage: "Start with the workspace expanded inside the terminal"},
		},
		Action: func(ctx context.Context, command *cli.Command) error {
			if command.Args().Len() > 1 || (command.Args().Present() && (!validStoreID(command.Args().First()) || command.IsSet("store-name"))) {
				return workspaceFailure("Pass one vector store ID (vs_...) or use --name with the exact store name.", nil)
			}
			if !workspaceFlagsAllowed(command) {
				return workspaceFailure("The vector store workspace needs ordinary terminal output. Use direct vector-store commands for output formats, extraction, quiet, or debug options.", nil)
			}
			input, output, terminal := w.terminal(command)
			if !terminal {
				return workspaceFailure("The vector store workspace needs terminal input and output with cursor support. Use vector-stores list, create, files, or search in scripts.", nil)
			}
			return w.launch(ctx, command, input, output)
		},
	})
}

func (w workspaceCommand) launch(ctx context.Context, command *cli.Command, input, output *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.options.NewService == nil {
		return workspaceFailure("The vector store workspace is unavailable.", nil)
	}
	service, err := w.options.NewService(ctx, command)
	if err != nil {
		return err
	}
	start := workspaceStart{fullScreen: command.Bool("full-screen")}
	id := command.Args().First()
	if command.IsSet("store-name") {
		start.store, err = getNamedStore(ctx, service, command.String("store-name"))
	} else if id != "" {
		start.store, err = service.GetStore(ctx, id)
	}
	if err != nil {
		return err
	}
	return w.run(ctx, service, w.options.ErrorMessage, input, output, start)
}

func workspaceTerminal(command *cli.Command) (*os.File, *os.File, bool) {
	root := command.Root()
	input, _ := root.Reader.(*os.File)
	output, _ := root.Writer.(*os.File)
	return input, output, input != nil && output != nil &&
		term.IsTerminal(input.Fd()) && term.IsTerminal(output.Fd()) &&
		!strings.EqualFold(os.Getenv("TERM"), "dumb")
}

func workspaceFlagsAllowed(command *cli.Command) bool {
	root := command.Root()
	for _, name := range []string{"format", "format-error", "transform", "transform-error", "raw-output", "quiet", "debug", "verbose"} {
		if !root.IsSet(name) {
			continue
		}
		if name == "format" || name == "format-error" {
			value := strings.ToLower(root.String(name))
			if value == "auto" || value == "text" {
				continue
			}
		}
		return false
	}
	return true
}

func workspaceFailure(message string, cause error) error {
	return &localcommands.LocalError{Message: message, Cause: cause}
}
