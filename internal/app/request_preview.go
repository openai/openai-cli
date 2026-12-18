package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

const requestPreviewMetadata = "openai-request-preview"

// The parser accepts switches as values. Count them separately so a later
// explicit --dry-run=false cannot conceal a missing value. An assignment
// such as --input=--help is unambiguously literal.
type requestSwitches struct {
	preview, help, version int
}

func countRequestSwitches(args []string) (count requestSwitches) {
	for _, arg := range args {
		raw, value, assigned := strings.Cut(arg, "=")
		switch name := strings.TrimSpace(raw); name {
		case "--dry-run", "-dry-run":
			count.preview++
		case "--version", "-version", "--v", "-v":
			// Even --version=false prints the version at the root.
			count.version++
		case "--help", "--h", "-help", "-h":
			if enabled, err := strconv.ParseBool(value); !assigned || raw != name || err != nil || enabled {
				count.help++
			}
		}
	}
	return count
}

// Genuine help returns before the root Before hook. Exclude operands the
// parser left positional (including those after --) and recognized previews.
func checkRequestSwitches(root *cli.Command, count requestSwitches) error {
	if count == (requestSwitches{}) {
		return nil
	}
	leaf, label, _ := parsedOutputCommand(root)
	if leaf == nil {
		return nil
	}
	positional := countRequestSwitches(leaf.Args().Slice())
	if count.preview > positional.preview+leaf.Count("dry-run") {
		if label == "schema generate" {
			return &commands.LocalError{Message: "schema generate does not support --dry-run. Check for a missing flag value. No request was sent."}
		}
		// JSON request previews report ordinary local errors. Admin
		// removal previews use exit status 3 for invalid arguments.
		if leaf.Metadata[requestPreviewMetadata] == true {
			return &commands.LocalError{Message: dryRunGuidance}
		}
		return &commands.LocalError{Message: dryRunGuidance, Cause: cli.Exit(dryRunGuidance, 3)}
	}
	if count.help > positional.help {
		return &commands.LocalError{Message: "Check for a missing value before the help flag. For literal text, use --option=--help."}
	}
	// The root version switch exits before this hook. Skill commands also
	// accept --version as a selector. Account for each parsed occurrence so
	// a valid selector cannot hide a switch consumed by another option.
	if count.version > positional.version+leaf.Count("version") {
		return &commands.LocalError{Message: "Check for a missing value before the version flag. For literal text, use --option=--version."}
	}
	return nil
}

const dryRunGuidance = "Use --dry-run on its own. Check that the preceding option has a value. For literal text, use --option=--dry-run."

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
			return &commands.LocalError{Message: dryRunGuidance}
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
