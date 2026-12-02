// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"context"
	"fmt"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

var adminOrganizationHealthAlertRulesCreate = requestflag.WithInnerFlags(cli.Command{
	Name:    "create",
	Usage:   "Create an organization-owned health alert rule.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[map[string]any]{
			Name:     "condition",
			Required: true,
			BodyPath: "condition",
		},
		&requestflag.Flag[string]{
			Name:     "name",
			Required: true,
			BodyPath: "name",
		},
		&requestflag.Flag[*bool]{
			Name:     "enabled",
			BodyPath: "enabled",
		},
		&requestflag.Flag[map[string]any]{
			Name:     "filters",
			BodyPath: "filters",
		},
		&requestflag.Flag[map[string]any]{
			Name:     "notifications",
			BodyPath: "notifications",
		},
	},
	Action:          handleAdminOrganizationHealthAlertRulesCreate,
	HideHelpCommand: true,
}, map[string][]requestflag.HasOuterFlag{
	"filters": {
		&requestflag.InnerFlag[any]{
			Name:       "filters.models",
			InnerField: "models",
		},
		&requestflag.InnerFlag[[]string]{
			Name:       "filters.observability-tags",
			InnerField: "observability_tags",
		},
		&requestflag.InnerFlag[any]{
			Name:       "filters.project-ids",
			InnerField: "project_ids",
		},
		&requestflag.InnerFlag[any]{
			Name:       "filters.service-tiers",
			InnerField: "service_tiers",
		},
	},
	"notifications": {
		&requestflag.InnerFlag[map[string]any]{
			Name:       "notifications.email",
			InnerField: "email",
		},
		&requestflag.InnerFlag[map[string]any]{
			Name:       "notifications.webhook",
			InnerField: "webhook",
		},
	},
})

var adminOrganizationHealthAlertRulesRetrieve = cli.Command{
	Name:    "retrieve",
	Usage:   "Retrieve the current configuration of an organization-owned health alert rule.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "alert-rule-id",
			Required:  true,
			PathParam: "alert_rule_id",
		},
	},
	Action:          handleAdminOrganizationHealthAlertRulesRetrieve,
	HideHelpCommand: true,
}

var adminOrganizationHealthAlertRulesUpdate = requestflag.WithInnerFlags(cli.Command{
	Name:    "update",
	Usage:   "Update an organization-owned health alert rule using its current version.\nOmitted fields are preserved.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "alert-rule-id",
			Required:  true,
			PathParam: "alert_rule_id",
		},
		&requestflag.Flag[int64]{
			Name:     "expected-version",
			Required: true,
			BodyPath: "expected_version",
		},
		&requestflag.Flag[map[string]any]{
			Name:     "condition",
			Usage:    "Update settings for the current condition type. To change the type, create a new alert rule.",
			BodyPath: "condition",
		},
		&requestflag.Flag[bool]{
			Name:     "enabled",
			BodyPath: "enabled",
		},
		&requestflag.Flag[map[string]any]{
			Name:     "filters",
			BodyPath: "filters",
		},
		&requestflag.Flag[string]{
			Name:     "name",
			BodyPath: "name",
		},
		&requestflag.Flag[map[string]any]{
			Name:     "notifications",
			Usage:    "Partially update notification settings. Omitted channels and fields retain their current values. An empty object resets both channels to disabled.",
			BodyPath: "notifications",
		},
	},
	Action:          handleAdminOrganizationHealthAlertRulesUpdate,
	HideHelpCommand: true,
}, map[string][]requestflag.HasOuterFlag{
	"filters": {
		&requestflag.InnerFlag[any]{
			Name:       "filters.models",
			InnerField: "models",
		},
		&requestflag.InnerFlag[[]string]{
			Name:       "filters.observability-tags",
			InnerField: "observability_tags",
		},
		&requestflag.InnerFlag[any]{
			Name:       "filters.project-ids",
			InnerField: "project_ids",
		},
		&requestflag.InnerFlag[any]{
			Name:       "filters.service-tiers",
			InnerField: "service_tiers",
		},
	},
	"notifications": {
		&requestflag.InnerFlag[map[string]any]{
			Name:       "notifications.email",
			InnerField: "email",
		},
		&requestflag.InnerFlag[map[string]any]{
			Name:       "notifications.webhook",
			InnerField: "webhook",
		},
	},
})

var adminOrganizationHealthAlertRulesList = cli.Command{
	Name:    "list",
	Usage:   "List organization-owned health alert rules. Follow next even when a page has no\ndata.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[bool]{
			Name:      "enabled",
			QueryPath: "enabled",
		},
		&requestflag.Flag[int64]{
			Name:      "limit",
			QueryPath: "limit",
		},
		&requestflag.Flag[string]{
			Name:      "page",
			QueryPath: "page",
		},
		&requestflag.Flag[string]{
			Name:      "type",
			Usage:     `Allowed values: "error_rate", "prompt_cache_hit_rate", "rate_limit_utilization", "service_tier_fallback_rate".`,
			QueryPath: "type",
		},
		&requestflag.Flag[int64]{
			Name:  "max-items",
			Usage: "The maximum number of items to return (use -1 for unlimited).",
		},
	},
	Action:          handleAdminOrganizationHealthAlertRulesList,
	HideHelpCommand: true,
}

var adminOrganizationHealthAlertRulesDelete = cli.Command{
	Name:    "delete",
	Usage:   "Delete an organization-owned health alert rule using its current version.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "alert-rule-id",
			Required:  true,
			PathParam: "alert_rule_id",
		},
		&requestflag.Flag[int64]{
			Name:      "expected-version",
			Required:  true,
			QueryPath: "expected_version",
		},
	},
	Action:          handleAdminOrganizationHealthAlertRulesDelete,
	HideHelpCommand: true,
}

func handleAdminOrganizationHealthAlertRulesCreate(ctx context.Context, cmd *cli.Command) error {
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

	params := openai.AdminOrganizationHealthAlertRuleNewParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Health.AlertRules.New(ctx, params, options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.health.alert_rules > (method) create",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:health:alert-rules create",
		Transform:      transform,
	})
}

func handleAdminOrganizationHealthAlertRulesRetrieve(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("alert-rule-id") && len(unusedArgs) > 0 {
		cmd.Set("alert-rule-id", unusedArgs[0])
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
	_, err = client.Admin.Organization.Health.AlertRules.Get(ctx, cmd.Value("alert-rule-id").(string), options...)
	if err != nil {
		return err
	}

	obj := gjson.ParseBytes(res)
	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	return ShowJSON(obj, ShowJSONOpts{
		Context:        ctx,
		Operation:      "(resource) admin.organization.health.alert_rules > (method) retrieve",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:health:alert-rules retrieve",
		Transform:      transform,
	})
}

func handleAdminOrganizationHealthAlertRulesUpdate(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("alert-rule-id") && len(unusedArgs) > 0 {
		cmd.Set("alert-rule-id", unusedArgs[0])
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

	params := openai.AdminOrganizationHealthAlertRuleUpdateParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Health.AlertRules.Update(
		ctx,
		cmd.Value("alert-rule-id").(string),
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
		Operation:      "(resource) admin.organization.health.alert_rules > (method) update",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:health:alert-rules update",
		Transform:      transform,
	})
}

func handleAdminOrganizationHealthAlertRulesList(ctx context.Context, cmd *cli.Command) error {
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

	params := openai.AdminOrganizationHealthAlertRuleListParams{}

	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	if format == "raw" {
		var res []byte
		options = append(options, option.WithResponseBodyInto(&res))
		_, err = client.Admin.Organization.Health.AlertRules.List(ctx, params, options...)
		if err != nil {
			return err
		}
		obj := gjson.ParseBytes(res)
		return ShowJSON(obj, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) admin.organization.health.alert_rules > (method) list",
			OutputKind:     outputResponse,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "admin:organization:health:alert-rules list",
			Transform:      transform,
		})
	} else {
		iter := client.Admin.Organization.Health.AlertRules.ListAutoPaging(ctx, params, options...)
		maxItems := int64(-1)
		if cmd.IsSet("max-items") {
			maxItems = cmd.Value("max-items").(int64)
		}
		return ShowJSONIterator(iter, maxItems, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) admin.organization.health.alert_rules > (method) list",
			OutputKind:     outputPageItem,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "admin:organization:health:alert-rules list",
			Transform:      transform,
		})
	}
}

func handleAdminOrganizationHealthAlertRulesDelete(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("alert-rule-id") && len(unusedArgs) > 0 {
		cmd.Set("alert-rule-id", unusedArgs[0])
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

	params := openai.AdminOrganizationHealthAlertRuleDeleteParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Health.AlertRules.Delete(
		ctx,
		cmd.Value("alert-rule-id").(string),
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
		Operation:      "(resource) admin.organization.health.alert_rules > (method) delete",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:health:alert-rules delete",
		Transform:      transform,
	})
}
