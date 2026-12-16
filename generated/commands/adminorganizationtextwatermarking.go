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

var adminOrganizationTextWatermarkingRetrieve = cli.Command{
	Name:            "retrieve",
	Usage:           "Get the organization's default text watermarking model selection. Available only\nto organizations enabled for text watermarking. Otherwise, returns HTTP 403 with\ncode text_watermarking_unavailable, even with a valid Admin API key.",
	Suggest:         true,
	Flags:           []cli.Flag{},
	Action:          handleAdminOrganizationTextWatermarkingRetrieve,
	HideHelpCommand: true,
}

var adminOrganizationTextWatermarkingUpdate = cli.Command{
	Name:    "update",
	Usage:   "Replace the organization's default text watermarking model selection. The bare\nmodel ID covers every `service_tier` except `ultrafast`, including `default`,\n`flex`, `fast`, and `priority`. For `auto`, the resolved tier determines the\nselection. To enable both regular and ultrafast requests where supported, send\n`{\"enabled_model_ids\": [\"gpt-6.2-sol\", \"gpt-6.2-sol (ultrafast)\"]}`. Use the\nsuffix only in watermarking settings. Keep the bare model ID in generation\nrequests. Available only to organizations enabled for text watermarking.\nOtherwise, returns HTTP 403 with code text_watermarking_unavailable, even with a\nvalid Admin API key.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[[]string]{
			Name:     "enabled-model-id",
			Usage:    "Replace the selected model IDs. An empty list disables watermarking. Accepts at most 100 distinct model IDs; duplicates are ignored.",
			BodyPath: "enabled_model_ids",
		},
	},
	Action:          handleAdminOrganizationTextWatermarkingUpdate,
	HideHelpCommand: true,
}

func handleAdminOrganizationTextWatermarkingRetrieve(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()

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
	_, err = client.Admin.Organization.TextWatermarking.Get(ctx, options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.text_watermarking > (method) retrieve",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:text-watermarking retrieve",
		Transform:      transform,
	})
}

func handleAdminOrganizationTextWatermarkingUpdate(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()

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

	params := openai.AdminOrganizationTextWatermarkingUpdateParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.TextWatermarking.Update(ctx, params, options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.text_watermarking > (method) update",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:text-watermarking update",
		Transform:      transform,
	})
}
