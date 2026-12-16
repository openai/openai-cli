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

var adminOrganizationWebhooksCreate = cli.Command{
	Name:    "create",
	Usage:   "Creates a webhook endpoint and returns its signing secret once. If a retry\nreports that the URL already exists after a lost response, list the endpoints\nand rotate the matching endpoint's secret.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[[]string]{
			Name:     "event-type",
			Usage:    "The event types that trigger deliveries to this endpoint.",
			Required: true,
			BodyPath: "event_types",
		},
		&requestflag.Flag[string]{
			Name:     "name",
			Usage:    "A human-readable name for the webhook endpoint.",
			Required: true,
			BodyPath: "name",
		},
		&requestflag.Flag[string]{
			Name:     "url",
			Usage:    "The HTTPS URL that receives webhook deliveries.",
			Required: true,
			BodyPath: "url",
		},
	},
	Action:          handleAdminOrganizationWebhooksCreate,
	HideHelpCommand: true,
}

var adminOrganizationWebhooksRetrieve = cli.Command{
	Name:    "retrieve",
	Usage:   "Retrieves a webhook endpoint for the authenticated organization.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "webhook-endpoint-id",
			Required:  true,
			PathParam: "webhook_endpoint_id",
		},
	},
	Action:          handleAdminOrganizationWebhooksRetrieve,
	HideHelpCommand: true,
}

var adminOrganizationWebhooksUpdate = cli.Command{
	Name:    "update",
	Usage:   "Updates a webhook endpoint for the authenticated organization.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "webhook-endpoint-id",
			Required:  true,
			PathParam: "webhook_endpoint_id",
		},
		&requestflag.Flag[[]string]{
			Name:     "event-type",
			Usage:    "The complete set of event types that should trigger deliveries.",
			BodyPath: "event_types",
		},
		&requestflag.Flag[string]{
			Name:     "name",
			Usage:    "A new human-readable name for the webhook endpoint.",
			BodyPath: "name",
		},
		&requestflag.Flag[string]{
			Name:     "url",
			Usage:    "A new HTTPS URL that receives webhook deliveries.",
			BodyPath: "url",
		},
	},
	Action:          handleAdminOrganizationWebhooksUpdate,
	HideHelpCommand: true,
}

var adminOrganizationWebhooksList = cli.Command{
	Name:    "list",
	Usage:   "Returns webhook endpoints for the authenticated organization in creation order.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[*string]{
			Name:      "after",
			Usage:     "ID of the last webhook endpoint from the previous page.",
			QueryPath: "after",
		},
		&requestflag.Flag[int64]{
			Name:      "limit",
			Usage:     "Maximum number of webhook endpoints to return. Defaults to 20.",
			QueryPath: "limit",
		},
		&requestflag.Flag[string]{
			Name:      "order",
			Usage:     "Creation order, with ID as the tie-breaker.",
			QueryPath: "order",
		},
		&requestflag.Flag[int64]{
			Name:  "max-items",
			Usage: "The maximum number of items to return (use -1 for unlimited).",
		},
	},
	Action:          handleAdminOrganizationWebhooksList,
	HideHelpCommand: true,
}

var adminOrganizationWebhooksDelete = cli.Command{
	Name:    "delete",
	Usage:   "Deletes a webhook endpoint for the authenticated organization.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "webhook-endpoint-id",
			Required:  true,
			PathParam: "webhook_endpoint_id",
		},
	},
	Action:          handleAdminOrganizationWebhooksDelete,
	HideHelpCommand: true,
}

var adminOrganizationWebhooksRotateSecret = cli.Command{
	Name:    "rotate-secret",
	Usage:   "Rotates the signing secret for a webhook endpoint in the authenticated\norganization.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "webhook-endpoint-id",
			Required:  true,
			PathParam: "webhook_endpoint_id",
		},
		&requestflag.Flag[bool]{
			Name:     "keep-old-secret-active-for-24-hours",
			Usage:    "Whether to keep the previous signing secret valid for 24 hours after rotation. Defaults to true for workspace safety alerts and false for other organization webhooks. Set to false to invalidate the previous secret immediately.",
			BodyPath: "keep_old_secret_active_for_24_hours",
		},
	},
	Action:          handleAdminOrganizationWebhooksRotateSecret,
	HideHelpCommand: true,
}

var adminOrganizationWebhooksTest = cli.Command{
	Name:    "test",
	Usage:   "Sends a sample event to a webhook endpoint for the authenticated organization.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "webhook-endpoint-id",
			Required:  true,
			PathParam: "webhook_endpoint_id",
		},
		&requestflag.Flag[string]{
			Name:     "event-type",
			Usage:    "The event type to send as a sample delivery.",
			Required: true,
			BodyPath: "event_type",
		},
	},
	Action:          handleAdminOrganizationWebhooksTest,
	HideHelpCommand: true,
}

func handleAdminOrganizationWebhooksCreate(ctx context.Context, cmd *cli.Command) error {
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

	params := openai.AdminOrganizationWebhookNewParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Webhooks.New(ctx, params, options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.webhooks > (method) create",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:webhooks create",
		Transform:      transform,
	})
}

func handleAdminOrganizationWebhooksRetrieve(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("webhook-endpoint-id") && len(unusedArgs) > 0 {
		cmd.Set("webhook-endpoint-id", unusedArgs[0])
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
	_, err = client.Admin.Organization.Webhooks.Get(ctx, cmd.Value("webhook-endpoint-id").(string), options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.webhooks > (method) retrieve",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:webhooks retrieve",
		Transform:      transform,
	})
}

func handleAdminOrganizationWebhooksUpdate(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("webhook-endpoint-id") && len(unusedArgs) > 0 {
		cmd.Set("webhook-endpoint-id", unusedArgs[0])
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

	params := openai.AdminOrganizationWebhookUpdateParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Webhooks.Update(
		ctx,
		cmd.Value("webhook-endpoint-id").(string),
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
		Operation:      "(resource) admin.organization.webhooks > (method) update",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:webhooks update",
		Transform:      transform,
	})
}

func handleAdminOrganizationWebhooksList(ctx context.Context, cmd *cli.Command) error {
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

	params := openai.AdminOrganizationWebhookListParams{}

	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	if format == "raw" {
		var res []byte
		options = append(options, option.WithResponseBodyInto(&res))
		_, err = client.Admin.Organization.Webhooks.List(ctx, params, options...)
		if err != nil {
			return err
		}
		obj := gjson.ParseBytes(res)
		return ShowJSON(obj, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) admin.organization.webhooks > (method) list",
			OutputKind:     outputResponse,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "admin:organization:webhooks list",
			Transform:      transform,
		})
	} else {
		iter := client.Admin.Organization.Webhooks.ListAutoPaging(ctx, params, options...)
		maxItems := int64(-1)
		if cmd.IsSet("max-items") {
			maxItems = cmd.Value("max-items").(int64)
		}
		return ShowJSONIterator(iter, maxItems, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) admin.organization.webhooks > (method) list",
			OutputKind:     outputPageItem,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "admin:organization:webhooks list",
			Transform:      transform,
		})
	}
}

func handleAdminOrganizationWebhooksDelete(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("webhook-endpoint-id") && len(unusedArgs) > 0 {
		cmd.Set("webhook-endpoint-id", unusedArgs[0])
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
	_, err = client.Admin.Organization.Webhooks.Delete(ctx, cmd.Value("webhook-endpoint-id").(string), options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.webhooks > (method) delete",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:webhooks delete",
		Transform:      transform,
	})
}

func handleAdminOrganizationWebhooksRotateSecret(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("webhook-endpoint-id") && len(unusedArgs) > 0 {
		cmd.Set("webhook-endpoint-id", unusedArgs[0])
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

	params := openai.AdminOrganizationWebhookRotateSecretParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Webhooks.RotateSecret(
		ctx,
		cmd.Value("webhook-endpoint-id").(string),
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
		Operation:      "(resource) admin.organization.webhooks > (method) rotate_secret",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:webhooks rotate-secret",
		Transform:      transform,
	})
}

func handleAdminOrganizationWebhooksTest(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("webhook-endpoint-id") && len(unusedArgs) > 0 {
		cmd.Set("webhook-endpoint-id", unusedArgs[0])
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

	params := openai.AdminOrganizationWebhookTestParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Webhooks.Test(
		ctx,
		cmd.Value("webhook-endpoint-id").(string),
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
		Operation:      "(resource) admin.organization.webhooks > (method) test",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:webhooks test",
		Transform:      transform,
	})
}
