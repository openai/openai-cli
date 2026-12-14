// Package schema generates and checks self-contained JSON schemas.
package schema

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

const maxSchemaBytes = 256 << 10

type Options struct {
	DefaultRequestOptions func(*cli.Command) []option.RequestOption
	Notice                func(context.Context, string) error
	ShowReceipt           func(context.Context, *cli.Command, string, int) error
	save                  func(context.Context, string, func() ([]byte, error)) error
}

type helpOrVersionIntent struct{}

// WithHelpOrVersionIntent records a local request before the parser can
// consume it as a global flag value. Never retain the argument list.
func WithHelpOrVersionIntent(ctx context.Context, argv []string) context.Context {
	for i, arg := range argv {
		// Detect padded switches even when a global string flag consumes
		// one as data. Leave the actual arguments and attached values alone.
		if i == 0 || !strings.HasPrefix(strings.TrimSpace(arg), "-") {
			continue
		}
		rawName, value, assigned := strings.Cut(arg, "=")
		name := strings.TrimSpace(rawName)
		switch name {
		case "-v", "--v", "-version", "--version":
			// The root parser shows the version whenever the flag is set,
			// including --version=false.
			return context.WithValue(ctx, helpOrVersionIntent{}, true)
		case "-h", "--h", "-help", "--help":
			// Only an exact disabled help switch is unambiguous. Parse the
			// original value so a trailing CR cannot turn into valid false.
			if enabled, err := strconv.ParseBool(value); !assigned || rawName != name || err != nil || enabled {
				return context.WithValue(ctx, helpOrVersionIntent{}, true)
			}
		}
	}
	return ctx
}

func Register(root *cli.Command, opts Options) {
	if root.Command("schema") != nil {
		return
	}
	if opts.save == nil {
		opts.save = withDestination
	}
	const scope = "Local checks cover a limited subset. Only the API can confirm Structured Outputs acceptance."
	generate := &cli.Command{
		Name: "generate", Usage: "Generate a JSON schema with one paid Responses request.",
		HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "model", Required: true, OnlyOnce: true, HideDefault: true, Usage: "Responses model with JSON mode support. No default."},
			&cli.StringFlag{Name: "description", Required: true, OnlyOnce: true, HideDefault: true, Usage: "Literal UTF-8 description up to 16 KiB. Start with text, without a leading dash. No file expansion."},
			&cli.StringFlag{Name: "output", Required: true, OnlyOnce: true, HideDefault: true, TakesFile: true, Usage: "New schema file in an existing directory. No overwrite or stdout."},
			&cli.StringFlag{Name: "max-output-tokens", Value: "8192", OnlyOnce: true, HideDefault: true, Usage: "Output token budget, 16 to 32768 in decimal. Default 8192."},
			&cli.BoolFlag{Name: "keep-candidate", Usage: "Save a structurally valid candidate if local checks fail; exit nonzero. Edit and recheck."},
		},
		Metadata: map[string]any{"help-content": clihelp.Content{
			InputNote: "Replace MODEL with your choice. Cost depends on the model and token usage. Results can vary. " +
				"API charges can apply even if local checks fail. The request sets store=false and never retries.",
			Description: "Use a trusted endpoint. The command ignores stdin and suppresses HTTP debug dumps. " +
				"Local checks reject optional keys. A required key that accepts null must still appear. Review the generated fields before use. " + scope,
			Examples: []clihelp.Example{{Command: `schema generate --model MODEL --description "An invoice with a required string ID" --output invoice.json`}},
			Notes:    "Formats and --transform apply to the receipt. Recheck edits for free with schema check --file invoice.json.",
		}},
		Action: withSignals(opts.generate),
	}
	check := &cli.Command{
		Name: "check", Usage: "Check a schema file locally for free. No API request or file changes.",
		HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "file", Required: true, OnlyOnce: true, HideDefault: true, TakesFile: true, Usage: "Regular UTF-8 JSON file up to 256 KiB."},
		},
		Metadata: map[string]any{commands.LocalUtilityMetadata: true, "help-content": clihelp.Content{
			InputNote: scope,
			Description: "Use inline schemas with an object root. Every object must require all properties and set additionalProperties to false. " +
				"Types include object, array with items, string, number, integer and boolean. Pair a type with null for nullable fields. " +
				"Other supported keywords include title, description, string enum and nested anyOf. " +
				"The checker rejects references and never resolves them. It never converts optional keys to nullable keys.",
			Examples: []clihelp.Example{{Command: "schema check --file invoice.json --format json"}},
			Notes:    "This local check needs no API key or network connection.",
		}},
		Action: withSignals(opts.check),
	}
	root.Commands = append(root.Commands, &cli.Command{
		Name: "schema", Usage: "Generate a schema with a paid request or check a file offline.",
		HideHelpCommand: true, Commands: []*cli.Command{generate, check},
		Metadata: map[string]any{commands.LocalUtilityMetadata: true, "help-command-section": "Tools and integrations",
			"help-content": clihelp.Content{Notes: "Only schema generate sends a paid request. Use schema check for free local checks."}},
	})
}

func problem(message string) error { return &commands.LocalError{Message: message} }

// Keep cleanup and publication warnings visible even when cancellation or
// another failure would take precedence. Only combine value-safe messages.
func fileOutcome(message string, cause error) error {
	return output.NewDownloadSaveError(fileOutcomeMessage(message, cause), cause)
}

func fileOutcomeMessage(message string, cause error) string {
	var previous *output.DownloadSaveError
	var local *commands.LocalError
	switch {
	case errors.As(cause, &previous):
		message = previous.Error() + " " + message
	case errors.As(cause, &local):
		message = local.Error() + " " + message
	case errors.Is(cause, context.Canceled):
		message = "Schema command canceled. " + message
	}
	return message
}

// The CLI displays one save diagnostic, even if several causes are joined.
// Only a verified save warrants instructions to edit the destination.
func rejectedCandidate(rejection *commands.LocalError, saveErr, cancellation error) error {
	message := "Candidate saved but local checks failed. Edit it and run schema check."
	if saveErr != nil {
		message = fileOutcomeMessage("The candidate failed local checks.", saveErr)
	}
	if cancellation != nil && !errors.Is(saveErr, context.Canceled) {
		message = "Schema command canceled. " + message
	}
	return output.NewDownloadSaveError(rejection.Message+" "+message, errors.Join(rejection, saveErr, cancellation))
}

func withSignals(action cli.ActionFunc) cli.ActionFunc {
	return func(parent context.Context, cmd *cli.Command) error {
		if cmd.Args().Present() {
			return problem("Schema commands take flags only. Remove extra arguments.")
		}
		ctx, stop := output.DownloadSignalContext(parent)
		err := action(ctx, cmd)
		// Stop drains queued signals and also cancels the derived context.
		stop()
		var interrupted *output.DownloadSignalError
		if errors.As(context.Cause(ctx), &interrupted) {
			if err == nil && cmd.Name == "generate" {
				err = fileOutcome(savedBeforeCancellation, interrupted)
			}
			return errors.Join(cli.Exit("Schema command canceled.", interrupted.SignalExitCode()), err, interrupted)
		}
		if err == nil && cmd.Name == "generate" && parent.Err() != nil {
			return fileOutcome(savedBeforeCancellation, parent.Err())
		}
		return errors.Join(err, parent.Err())
	}
}

const savedBeforeCancellation = "The schema was saved. Inspect the file before generating again."

func (opts Options) generate(ctx context.Context, cmd *cli.Command) error {
	if ctx.Value(helpOrVersionIntent{}) == true {
		return problem("A flag may have consumed a help or version switch. Check missing values or run schema generate --help. No request was sent.")
	}
	model, description, path := cmd.String("model"), cmd.String("description"), cmd.String("output")
	if model == "" || len(model) > 256 || !utf8.ValidString(model) || strings.HasPrefix(model, "-") ||
		strings.IndexFunc(model, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return problem("Supply --model with a model ID of up to 256 bytes without spaces or control characters.")
	}
	if len(description) > 16<<10 || !utf8.ValidString(description) || strings.TrimSpace(description) == "" {
		return problem("Supply --description with nonempty literal UTF-8 text up to 16 KiB.")
	}
	// A missing value can consume the next switch, including -h=true.
	if strings.HasPrefix(strings.TrimSpace(description), "-") {
		return problem("Start --description with text before any leading dash. Use schema generate --help for usage.")
	}
	if strings.HasPrefix(strings.TrimSpace(path), "-") {
		return problem("Choose a new file for --output. Use a path like ./-name.json for filenames starting with a dash.")
	}
	tokens, err := strconv.ParseUint(cmd.String("max-output-tokens"), 10, 16)
	if err != nil || tokens < 16 || tokens > 32768 {
		return problem("Set --max-output-tokens to a decimal integer from 16 to 32768.")
	}
	var size int
	var rejection *commands.LocalError
	keep := cmd.Bool("keep-candidate")
	err = opts.save(ctx, path, func() ([]byte, error) {
		data, err := opts.requestSchema(ctx, cmd, model, description, int(tokens))
		if err != nil {
			return nil, err
		}
		size = len(data)
		if keep {
			if len(data) > maxSchemaBytes {
				return nil, problem("The schema exceeds 256 KiB. Simplify the schema.")
			}
			if _, err := jsonObject(ctx, data); err != nil {
				return nil, err
			}
		}
		if err := checkSchema(ctx, data); err != nil {
			// Cancellation is not a validation rejection.
			if !keep || !errors.As(err, &rejection) {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return data, nil
	})
	if rejection != nil {
		return rejectedCandidate(rejection, err, ctx.Err())
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fileOutcome(savedBeforeCancellation, err)
	}
	if err := opts.ShowReceipt(ctx, cmd, "saved", size); err != nil {
		return output.NewReceiptError(err)
	}
	return nil
}

func (opts Options) check(ctx context.Context, cmd *cli.Command) error {
	data, err := readSchema(ctx, cmd.String("file"))
	if err != nil {
		return err
	}
	if err := checkSchema(ctx, data); err != nil {
		return err
	}
	if err := opts.ShowReceipt(ctx, cmd, "checked", len(data)); err != nil {
		return &commands.LocalError{Message: "Local checks passed, but the receipt could not be written. Check stdout and stderr.", Cause: err}
	}
	return nil
}
