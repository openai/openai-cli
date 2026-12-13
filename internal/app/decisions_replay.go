package app

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/decisions"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

func configureDecisionsReplay(root *cli.Command) {
	group := root.Command("decisions")
	if group == nil {
		return
	}
	create := group.Command("create")
	if create == nil {
		return
	}
	request.EnableRequestFile(create)
	request.RequestFileFlag(create).Usage += " Keep @ strings in the request literal."
	create.DisableSliceFlagSeparator = true // A comma can be part of a filename.
	create.Flags = append(create.Flags, decisions.PlaygroundImageFlag())
	group.Commands = append(group.Commands, decisions.EditCommand(sendDecision))
}

// Only the bare resource in an interactive shell opens the editor. Leave
// explicit help, automation, unknown subcommands and generated actions alone.
func decisionEditorArgs(args []string) []string {
	if len(args) == 2 && args[1] == "decisions" && term.IsTerminal(os.Stdin.Fd()) &&
		terminal.AutomaticPresentation("auto", term.IsTerminal(os.Stdout.Fd()), os.Getenv) {
		return []string{args[0], "decisions", "edit"}
	}
	return args
}

func sendDecision(ctx context.Context, cmd *cli.Command, body []byte) ([]byte, error) {
	// The editor owns stdin and has already resolved the operator's attachments.
	// Reuse the CLI's header, authentication, endpoint and mTLS policy.
	options, err := FlagOptions(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, EmptyBody, true)
	if err != nil {
		return nil, err
	}
	client := openai.NewClient(GetDefaultRequestOptions(cmd)...)
	var response []byte
	options = append(options, option.WithRequestBody("application/json", body), option.WithResponseBodyInto(&response), option.WithMaxRetries(0))
	_, err = client.Decisions.New(ctx, openai.DecisionNewParams{}, options...)
	return response, err
}

// Only the two image positions exported by Playground can consume a path.
// A URL, filename or nested object inside user-supplied JSON never selects a file.
func restoreDecisionImages(ctx context.Context, body any, paths []string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	fields, _ := body.(map[string]any)
	var slots []map[string]any
	for _, source := range [][2]string{{"input", "content"}, {"questions", "instructions"}} {
		items, _ := fields[source[0]].([]any)
		for _, item := range items {
			obj, _ := item.(map[string]any)
			parts, _ := obj[source[1]].([]any)
			for _, part := range parts {
				if err := ctx.Err(); err != nil {
					return err
				}
				image, _ := part.(map[string]any)
				url, _ := image["image_url"].(string)
				if image["type"] == "input_image" && strings.HasPrefix(url, "data:image/") && strings.HasSuffix(url, ";base64,...") {
					slots = append(slots, image)
				}
			}
		}
	}
	if len(slots) != len(paths) {
		return &commands.LocalError{Message: fmt.Sprintf("The number of Playground image placeholders (%d) must match the number of files (%d). Supply one --playground-image per placeholder, input first, then questions.", len(slots), len(paths))}
	}
	for i, slot := range slots {
		url, err := decisionImageURL(ctx, paths[i], slot["image_url"].(string), i+1)
		if err != nil {
			return err
		}
		slot["image_url"] = url
	}
	return nil
}

func decisionImageURL(ctx context.Context, path, placeholder string, position int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	kind := strings.TrimSuffix(strings.TrimPrefix(placeholder, "data:"), ";base64,...")
	url, err := images.AttachmentURL(ctx, path, kind)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", &commands.LocalError{Message: fmt.Sprintf("Check --playground-image %d. Use a readable PNG, JPEG or WebP file matching the export. Keep it unchanged during replay.", position)}
	}
	return url, nil
}
