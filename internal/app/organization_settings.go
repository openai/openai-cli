package app

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func runOrganizationSettingsRequest(ctx context.Context, command *cli.Command, method, path string, body map[string]any) error {
	opts, err := prepareAdminRead(command)
	if err != nil {
		return err
	}

	// The Go SDK's generic request method prefers a bearer/project credential.
	// Clear that input so the SDK selects the Admin API key and still respects
	// caller-supplied Authorization headers and the ordinary transport options.
	client := openai.NewClient(append(GetDefaultRequestOptions(command), option.WithAPIKey(""))...)
	var requestBody any
	if body != nil {
		requestBody = body
	}
	var response []byte
	if err := client.Execute(ctx, method, path, requestBody, &response, opts...); err != nil {
		return err
	}
	if !utf8.Valid(response) || !json.Valid(response) {
		return &localcommands.LocalError{Message: "The API returned invalid JSON for organization settings."}
	}
	root := command.Root()
	return ShowJSON(gjson.ParseBytes(response), ShowJSONOpts{
		Context: ctx, OutputKind: OutputResponse, Format: command.String("format"),
		ExplicitFormat: command.IsSet("format"), RawOutput: command.Bool("raw-output"),
		Transform: command.String("transform"), Stdout: root.Writer, Stderr: root.ErrWriter,
	})
}
