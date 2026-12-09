package vectorstores

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	localcommands "github.com/openai/openai-cli/internal/commands"
	cliinput "github.com/openai/openai-cli/internal/input"
	"github.com/openai/openai-go/v4"
	"github.com/urfave/cli/v3"
)

// DuplicateError preserves recovery instructions when an API error follows a write.
type DuplicateError struct {
	message string
	cause   error
}

func (e *DuplicateError) Error() string { return e.message }
func (e *DuplicateError) Unwrap() error { return e.cause }

func duplicateCommand(options Options) *cli.Command {
	return &cli.Command{
		Name: "duplicate", Usage: "Create a new store and reindex its source files",
		ArgsUsage: "[VECTOR_STORE_ID]", HideHelpCommand: true,
		Description: "Select the source by ID or --store-name, then supply --name and --yes. " +
			"Reindexing can incur storage charges. The result describes the new store at creation. Check indexing with files list.",
		Flags: []cli.Flag{
			NameFlag(true),
			&cli.StringFlag{Name: "vector-store-id", OnlyOnce: true, Usage: "ID of the source vector store"},
			&cli.StringFlag{Name: "name", OnlyOnce: true, Usage: "Name for the new store"},
			&cli.BoolFlag{Name: "yes", OnlyOnce: true, Usage: "Confirm creation and reindexing, which can incur storage charges"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runDuplicate(ctx, cmd, options)
		},
	}
}

func runDuplicate(ctx context.Context, cmd *cli.Command, options Options) error {
	sources := cmd.Args().Len()
	id := cmd.Args().First()
	if cmd.IsSet("vector-store-id") {
		sources++
		id = cmd.String("vector-store-id")
	}
	byName := cmd.IsSet("store-name")
	if byName {
		sources++
	}
	if sources != 1 || (!byName && !validStoreID(id)) {
		return workspaceFailure("Choose a single source store by ID or --store-name.", nil)
	}
	name := strings.TrimSpace(cmd.String("name"))
	if name == "" {
		return workspaceFailure("Set the new store name with --name.", nil)
	}
	if !cmd.Bool("yes") {
		return workspaceFailure("Duplicating a store reindexes its files and can incur storage charges. Pass --yes to confirm.", nil)
	}
	// This multi-request command cannot apply a piped API body to a single operation.
	if cliinput.IsPiped(os.Stdin) {
		var b [1]byte
		if n, err := cliinput.ReadFile(ctx, os.Stdin, b[:]); n != 0 || !errors.Is(err, io.EOF) {
			return workspaceFailure("The duplicate command takes flags and a source store. Remove piped input.", err)
		}
	}
	service, err := options.NewService(ctx, cmd)
	if err != nil {
		return err
	}
	var result *openai.VectorStore
	if byName {
		source, lookupErr := getNamedStore(ctx, service, cmd.String("store-name"))
		if lookupErr != nil {
			return lookupErr
		}
		result, err = duplicateReviewedStore(ctx, service, source, name)
	} else {
		result, err = DuplicateStore(ctx, service, id, name)
	}
	if err != nil {
		if local, ok := err.(*localcommands.LocalError); ok && local.Cause != nil {
			message := local.Message
			var api *openai.Error
			if errors.As(err, &api) {
				message += fmt.Sprintf(" HTTP status %d.", api.StatusCode)
			}
			return &DuplicateError{message: message, cause: err}
		}
		return err
	}
	if err := options.WriteStore(ctx, cmd, result); err != nil {
		return &DuplicateError{message: "Created " + result.ID + ". Could not display the result. Check the store before retrying.", cause: err}
	}
	return nil
}
