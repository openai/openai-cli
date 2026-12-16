// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"context"
	"fmt"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

var adminOrganizationProjectsTextWatermarkingRetrieve = cli.Command{
	Name:    "retrieve",
	Usage:   "Get a project's effective text watermarking model selection. Available only to\norganizations enabled for text watermarking. Otherwise, returns HTTP 403 with\ncode text_watermarking_unavailable, even with a valid Admin API key.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "project-id",
			Required:  true,
			PathParam: "project_id",
		},
	},
	Action:          handleAdminOrganizationProjectsTextWatermarkingRetrieve,
	HideHelpCommand: true,
}

var adminOrganizationProjectsTextWatermarkingUpdate = cli.Command{
	Name:    "update",
	Usage:   "Replace a project's text watermarking selection or restore the organization\ndefault. The bare model ID covers every `service_tier` except `ultrafast`,\nincluding `default`, `flex`, `fast`, and `priority`. For `auto`, the resolved\ntier determines the selection. To enable both regular and ultrafast requests\nwhere supported, send\n`{\"enabled_model_ids\": [\"gpt-6.2-sol\", \"gpt-6.2-sol (ultrafast)\"]}`. Use the\nsuffix only in watermarking settings. Keep the bare model ID in generation\nrequests. An empty object reads the current settings without changing them. If\nthe project cannot see all selected fine-tuned models, the read fails with HTTP\n409 and `error.code` set to `text_watermarking_selection_incomplete`. Restore\naccess to read the full list. The saved selection stays intact. A concurrent\nwrite can also return HTTP 409 with a null error code. In that case, read the\nlatest settings and retry. Available only to organizations enabled for text\nwatermarking. Otherwise, returns HTTP 403 with code\ntext_watermarking_unavailable, even with a valid Admin API key.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "project-id",
			Required:  true,
			PathParam: "project_id",
		},
		&requestflag.Flag[[]string]{
			Name:     "enabled-model-id",
			Usage:    "Replace the selected model IDs. An empty list disables watermarking. Accepts at most 100 distinct model IDs; duplicates are ignored.",
			BodyPath: "enabled_model_ids",
		},
		&requestflag.Flag[string]{
			Name:     "source",
			Usage:    "Use organization_default to restore inheritance without enabled_model_ids. Use project_override with enabled_model_ids to create an override. A model list without source also creates an override.",
			BodyPath: "source",
		},
	},
	Action:          handleAdminOrganizationProjectsTextWatermarkingUpdate,
	HideHelpCommand: true,
}

func handleAdminOrganizationProjectsTextWatermarkingRetrieve(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("project-id") && len(unusedArgs) > 0 {
		cmd.Set("project-id", unusedArgs[0])
		unusedArgs = unusedArgs[1:]
	}
	if len(unusedArgs) > 0 {
		return fmt.Errorf("Unexpected extra arguments: %v", unusedArgs)
	}

	options, err := flagOptions(
		cmd,
		apiquery.NestedQueryFormatBrackets,
		apiquery.ArrayQueryFormatBrackets,
		EmptyBody,
		false,
	)
	if err != nil {
		return err
	}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Projects.TextWatermarking.Get(ctx, cmd.Value("project-id").(string), options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.projects.text_watermarking > (method) retrieve",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:projects:text-watermarking retrieve",
		Transform:      transform,
	})
}

func handleAdminOrganizationProjectsTextWatermarkingUpdate(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("project-id") && len(unusedArgs) > 0 {
		cmd.Set("project-id", unusedArgs[0])
		unusedArgs = unusedArgs[1:]
	}
	if len(unusedArgs) > 0 {
		return fmt.Errorf("Unexpected extra arguments: %v", unusedArgs)
	}

	options, err := flagOptions(
		cmd,
		apiquery.NestedQueryFormatBrackets,
		apiquery.ArrayQueryFormatBrackets,
		ApplicationJSON,
		false,
	)
	if err != nil {
		return err
	}

	params := openai.AdminOrganizationProjectTextWatermarkingUpdateParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Projects.TextWatermarking.Update(
		ctx,
		cmd.Value("project-id").(string),
		params,
		options...,
	)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.projects.text_watermarking > (method) update",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:projects:text-watermarking update",
		Transform:      transform,
	})
}
