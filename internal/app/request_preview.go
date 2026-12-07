package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

const requestPreviewMetadata = "openai-request-preview"

func hasDryRunOption(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	for _, arg := range argv[1:] {
		name, _, _ := strings.Cut(strings.TrimSpace(arg), "=")
		if name == "--dry-run" || name == "-dry-run" {
			return true
		}
	}
	return false
}

func invalidDryRunOption() error {
	return &commands.LocalError{Message: "Use --dry-run on its own. Check that the preceding option has a value. For literal text, use --option=--dry-run."}
}

// Only opt in actions whose complete request is a single JSON POST prepared
// by FlagOptions. Return before creating a client or starting response handlers.
func configureRequestPreview(action *cli.Command, path string) {
	action.Metadata[requestPreviewMetadata] = true
	action.Flags = append(action.Flags, &cli.BoolFlag{
		Name: "dry-run", OnlyOnce: true, HideDefault: true,
		Usage: "Check the request locally and show its redacted JSON body without contacting the API.",
	})
	next := action.Action
	action.Action = func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.IsSet("dry-run") {
			return next(ctx, cmd)
		}
		if !cmd.Bool("dry-run") {
			return invalidDryRunOption()
		}
		return previewRequest(ctx, cmd, path)
	}
}

func previewRequest(ctx context.Context, cmd *cli.Command, path string) error {
	root := cmd.Root()
	if cmd.Args().Present() {
		return &commands.LocalError{Message: "Unexpected arguments. Use --help to check the request options."}
	}
	if root.IsSet("transform") || root.Bool("raw-output") || cmd.IsSet("max-items") || cmd.Bool("answer-only") || cmd.IsSet("image-output-dir") {
		return &commands.LocalError{Message: "Remove response output options when using --dry-run."}
	}
	encoder := json.NewEncoder(output.Writer{Context: ctx, Sink: root.Writer})
	switch strings.ToLower(root.String("format")) {
	case "", "auto", "text", "pretty":
		encoder.SetIndent("", "  ")
	case "json", "jsonl", "raw":
	default:
		return &commands.LocalError{Message: "Use --format json or omit --format for --dry-run."}
	}
	var body []byte
	_, err := FlagOptions(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets,
		ApplicationJSON, false, func(data []byte) { body = data })
	if err != nil {
		return err
	}
	preview, err := request.RedactedBody(cmd, body)
	if err != nil {
		return &commands.LocalError{Message: "The request preview requires a JSON or YAML object."}
	}
	return encoder.Encode(struct {
		DryRun         bool           `json:"dry_run"`
		Method         string         `json:"method"`
		Path           string         `json:"path"`
		Body           map[string]any `json:"body"`
		RedactedFields int            `json:"additional_redacted_fields,omitempty"`
	}{true, http.MethodPost, path, preview.Fields, preview.Additional})
}
