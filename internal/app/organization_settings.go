package app

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	localcommands "github.com/openai/openai-cli/internal/commands"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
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
	return showAdminSettings(ctx, command, response, "organization settings")
}

func runProjectServiceTierRequest(ctx context.Context, command *cli.Command, projectID string, update *openai.AdminOrganizationProjectServiceTierSettingUpdateParams) error {
	opts, err := prepareAdminRead(command)
	if err != nil {
		return err
	}
	client := openai.NewClient(GetDefaultRequestOptions(command)...)
	tiers := client.Admin.Organization.Projects.ServiceTierSettings
	var response []byte
	opts = append(opts, option.WithResponseBodyInto(&response))
	if update == nil {
		_, err = tiers.Get(ctx, projectID, opts...)
	} else {
		opts = append(opts, requestconfig.ConfirmedMutationOptions(command, false)...)
		_, err = tiers.Update(ctx, projectID, *update, opts...)
	}
	if err != nil {
		return err
	}
	return showAdminSettings(ctx, command, response, "project service tier settings")
}

func showAdminSettings(ctx context.Context, command *cli.Command, response []byte, resource string) error {
	if !utf8.Valid(response) || !json.Valid(response) {
		return &localcommands.LocalError{Message: "The API returned invalid JSON for " + resource + "."}
	}
	root := command.Root()
	return ShowJSON(gjson.ParseBytes(response), ShowJSONOpts{
		Context: ctx, OutputKind: OutputResponse, Format: command.String("format"),
		ExplicitFormat: command.IsSet("format"), RawOutput: command.Bool("raw-output"),
		Transform: command.String("transform"), Stdout: root.Writer, Stderr: root.ErrWriter,
	})
}
