package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/jsonview"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

// Register before list browsing and subgroup cloning. Export shares the
// generated list's query flags, without its item cap or interactive controls.
func configureStoredCompletions(root *cli.Command) {
	group := root.Command("chat:completions")
	if group == nil || group.Command("export") != nil {
		return
	}
	list := group.Command("list")
	if list == nil || list.Action == nil {
		return
	}
	next := list.Action
	list.Action = func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Root().String("format") != "jsonl" || cmd.Args().Present() || cmd.IsSet("max-items") && cmd.Int64("max-items") >= 0 {
			return next(ctx, cmd)
		}
		records, err := newStoredCompletionRecords(ctx, cmd)
		if err != nil {
			return err
		}
		return ShowJSONIterator(records, -1, ShowJSONOpts{
			Context: ctx, Operation: "(resource) chat.completions > (method) list", Title: "chat:completions list",
			OutputKind: OutputPageItem, Format: "jsonl", ExplicitFormat: true,
			Transform: cmd.Root().String("transform"), RawOutput: cmd.Root().Bool("raw-output"),
		})
	}
	setCompleteHelpContent(list, clihelp.Content{
		Description: list.Description,
		Examples:    []clihelp.Example{{Description: "Print every matching stored completion as JSONL", Command: "chat completions list --format jsonl --max-items -1"}},
		CompactNote: "Use chat completions export --output FILE to save all matching pages without overwriting a file.",
	})

	export := &cli.Command{
		Name: "export", Usage: "Export all matching stored Chat Completions to JSONL.",
		Action: exportStoredCompletions, HideHelpCommand: true, Suggest: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Required: true, OnlyOnce: true, TakesFile: true,
				Usage: "New JSONL file or - for stdout. Existing files are never overwritten."},
		},
		Metadata: map[string]any{
			"completion-root-flag-values": map[string][]string{"format": {"auto", "jsonl"}},
		},
	}
	for _, flag := range list.Flags {
		if query, ok := flag.(requestflag.InRequest); ok && query.GetQueryPath() != "" {
			if metadata, ok := flag.(*requestflag.Flag[map[string]any]); ok && metadata.Name == "metadata" {
				metadata.Usage = `Filter with one object, for example --metadata '{"run":"demo"}'. Do not repeat this flag. Use up to 16 string pairs. Keys allow 64 characters and values allow 512.`
				// A blank operand or a discarded second document could clear the
				// metadata filter, even when overriding a restrictive request file.
				exportMetadata := *metadata
				exportMetadata.RequireDocument = true
				flag = &exportMetadata
			}
			// List help rewrites its page size to describe interactive browsing.
			if limit, ok := flag.(*requestflag.Flag[int64]); ok && limit.Name == "limit" {
				pageSize := *limit
				pageSize.Usage = "Items per API page. Export always reads all matching pages."
				flag = &pageSize
			}
			export.Flags = append(export.Flags, flag)
		}
	}
	filters := storedCompletionFilterFlags()
	export.Flags = append(export.Flags, filters...)
	request.EnableRequestFile(export)
	request.SetRequestDocumentValidator(export, validateStoredCompletionFilters)
	const formatHelp = "Export accepts --format auto or jsonl. Use chat completions list for other formats or field extraction."
	setCompleteHelpContent(export, clihelp.Content{
		Summary: "Export all matching stored Chat Completions as JSONL.",
		Description: "Export includes completions stored with store=true or by default through the project's API call logging setting. The API filters by model and metadata. " +
			"The CLI checks dates, text and tool calls locally on every page. Text searches ignore case. All filters must match. " +
			"Each line preserves the returned choices, metadata and other fields. Input messages stay separate. A failed export can leave partial stdout.",
		CompactNote:       "Export saves all replies in each matching record, including completions stored by default. Input messages stay separate. Use --order desc for newest first.",
		SearchFilters:     filters,
		InheritedFlagHelp: map[string]string{"format": formatHelp, "transform": formatHelp, "raw-output": formatHelp},
		Examples: []clihelp.Example{
			{Description: "Save all matching pages to a new file", Command: "chat completions export --model model-demo --output completions.jsonl"},
			{Description: "Find responses containing a phrase across all pages", Command: "chat completions export --output-contains 'order shipped' --output -"},
		},
	})
	setBriefFlagDescriptions(export, map[string]string{
		"output":             "New JSONL file or - for stdout. Never overwrites.",
		"request-file":       "Read JSON or YAML filters from a file or - for stdin.",
		"model":              "Filter by model ID.",
		"limit":              "Items per page. Export reads every page.",
		"after":              "Start after this completion ID.",
		"metadata":           "Filter by metadata key-value pairs in JSON or YAML.",
		"order":              "Timestamp order, asc (default) or desc.",
		"from":               "On or after this UTC date (YYYY-MM-DD).",
		"to":                 "Before this UTC date (YYYY-MM-DD).",
		"input-contains":     "Search input messages. Makes extra requests.",
		"output-contains":    "Search replies, refusals and audio transcripts.",
		"tool":               "Match the exact tool name, including case.",
		"tool-call-contains": "Search tool call IDs, names, arguments or input.",
		"has-tool-calls":     "Only completions with tool calls.",
		"no-tool-calls":      "Only completions without tool calls.",
	})
	group.Commands = append(group.Commands, export)
}

// Silently ignoring an unknown filter could export the entire project.
func validateStoredCompletionFilters(cmd *cli.Command, input any) error {
	invalid := &commands.LocalError{Message: "Supply a JSON or YAML object with only model, metadata, after, limit and order. Choose the destination with --output."}
	fields, ok := input.(map[string]any)
	if !ok {
		return invalid
	}
	for name, value := range fields {
		switch name {
		case "model", "after", "limit", "order":
		case "metadata":
			// Re-parsing a string such as "null" as flag text could remove the filter.
			if _, object := value.(map[string]any); !object && value != nil && !cmd.IsSet("metadata") {
				return &commands.LocalError{Message: "Supply metadata as an object of string pairs or null in the export filters."}
			}
		default:
			return invalid
		}
	}
	return nil
}

func exportStoredCompletions(ctx context.Context, cmd *cli.Command) error {
	root, path := cmd.Root(), cmd.String("output")
	if cmd.Args().Present() || path == "" {
		return &commands.LocalError{Message: "Choose a new file with --output PATH or use --output - for stdout."}
	}
	if format := root.String("format"); (format != "" && format != "auto" && format != "jsonl") || root.String("transform") != "" || root.Bool("raw-output") {
		return &commands.LocalError{Message: "Export writes complete JSONL records. Use chat completions list for other formats or field extraction."}
	}
	if cmd.Count("metadata") > 1 {
		return &commands.LocalError{Message: "Combine all metadata filters in a single --metadata object."}
	}
	filters, err := storedCompletionFiltersFromFlags(cmd)
	if err != nil {
		return err
	}
	records, err := newStoredCompletionRecords(ctx, cmd)
	if err != nil {
		return err
	}
	// Check the effective flag after stdin and explicit overrides have merged.
	// Empty nested arrays and maps would disappear during query encoding.
	metadata, _ := cmd.Value("metadata").(map[string]any)
	for _, value := range metadata {
		if _, ok := value.(string); !ok {
			return &commands.LocalError{Message: "Use string values for every metadata filter. Quote numbers and booleans in JSON or YAML."}
		}
	}
	var count int64
	write := func(out io.Writer) error {
		var writeErr error
		count, writeErr = writeStoredCompletions(records, filters, out)
		return writeErr
	}
	// A closed debug or receipt pipe must not bypass file cleanup. Unlike
	// list, export treats every failed destination write as an error.
	output.IgnoreSIGPIPE()
	if path == "-" {
		records.interruptRequests = true
		err = write(root.Writer)
	} else {
		var saved bool
		err = withExportSignals(ctx, func(saveCtx context.Context) error {
			records.ctx = saveCtx
			saveErr := output.SaveNewFile(saveCtx, path, write)
			saved = saveErr == nil
			return saveErr
		})
		if saved && err != nil {
			err = output.NewDownloadSaveError("The file was saved before interruption. Check the destination before retrying.", err)
		}
	}
	if err != nil {
		return &storedCompletionExportError{cause: err, stdout: path == "-", count: count}
	}
	receipt := fmt.Sprintf("Stored completions: %d\nAll pages fetched.", count)
	if path != "-" {
		receipt = "Saved " + readable.InlineText(path) + "\n" + receipt
	}
	return ReportSaveReceipt(cmd, os.Stderr, receipt, ctx.Err())
}

func writeStoredCompletions(records *storedCompletionRecords, filters storedCompletionFilters, out io.Writer) (int64, error) {
	var count int64
	terminal := isTerminal(out)
	for records.Next() {
		item := records.Current().Result
		match, err := filters.matches(records, item)
		if err != nil {
			return count, err
		}
		if !match {
			continue
		}
		if terminal {
			item.Raw = jsonview.EscapeTerminalJSON(item.Raw)
		}
		line, err := output.FormatJSON(item, output.FormatOptions{Format: "jsonl"}, out, false)
		if err != nil {
			return count, err
		}
		if err := records.ctx.Err(); err != nil {
			return count, err
		}
		n, err := out.Write(line)
		if n == len(line) {
			count++
		} else if err == nil {
			err = io.ErrShortWrite
		}
		if err != nil {
			return count, &commands.LocalError{Message: "Could not write the export. Check the destination and available space.", Cause: err}
		}
	}
	return count, errors.Join(records.Err(), records.ctx.Err())
}

type storedCompletionExportError struct {
	cause  error
	stdout bool
	count  int64
}

func (e *storedCompletionExportError) Unwrap() error { return e.cause }

func (e *storedCompletionExportError) Error() string {
	if e.stdout {
		return fmt.Sprintf("Export incomplete. Complete records written: %d. Stdout may contain a partial final record.", e.count)
	}
	var save *output.DownloadSaveError
	if errors.As(e.cause, &save) {
		return save.Error()
	}
	return fmt.Sprintf("Export incomplete. No destination file was created.\nComplete records processed: %d.", e.count)
}

func (e *storedCompletionExportError) ExitCode() int {
	var signal *output.DownloadSignalError
	if errors.As(e.cause, &signal) {
		return signal.SignalExitCode()
	}
	if errors.Is(e.cause, context.Canceled) {
		return 130
	}
	return 1
}
