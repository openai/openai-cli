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

var adminOrganizationProjectsHealthAlertRulesCreate = requestflag.WithInnerFlags(cli.Command{
	Name:    "create",
	Usage:   "Create a project-owned health alert rule. Project filters are bound to the URL\nproject.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "project-id",
			Required:  true,
			PathParam: "project_id",
		},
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
	Action:          handleAdminOrganizationProjectsHealthAlertRulesCreate,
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

var adminOrganizationProjectsHealthAlertRulesRetrieve = cli.Command{
	Name:    "retrieve",
	Usage:   "Retrieve the current configuration of a health alert rule owned by this project.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "project-id",
			Required:  true,
			PathParam: "project_id",
		},
		&requestflag.Flag[string]{
			Name:      "alert-rule-id",
			Required:  true,
			PathParam: "alert_rule_id",
		},
	},
	Action:          handleAdminOrganizationProjectsHealthAlertRulesRetrieve,
	HideHelpCommand: true,
}

var adminOrganizationProjectsHealthAlertRulesUpdate = requestflag.WithInnerFlags(cli.Command{
	Name:    "update",
	Usage:   "Update a project-owned health alert rule using its current version. Omitted\nfields are preserved.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "project-id",
			Required:  true,
			PathParam: "project_id",
		},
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
	Action:          handleAdminOrganizationProjectsHealthAlertRulesUpdate,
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

var adminOrganizationProjectsHealthAlertRulesList = cli.Command{
	Name:    "list",
	Usage:   "List health alert rules owned by this project. Follow next even when a page has\nno data.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "project-id",
			Required:  true,
			PathParam: "project_id",
		},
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
	Action:          handleAdminOrganizationProjectsHealthAlertRulesList,
	HideHelpCommand: true,
}

var adminOrganizationProjectsHealthAlertRulesDelete = cli.Command{
	Name:    "delete",
	Usage:   "Delete a project-owned health alert rule using its current version.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "project-id",
			Required:  true,
			PathParam: "project_id",
		},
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
	Action:          handleAdminOrganizationProjectsHealthAlertRulesDelete,
	HideHelpCommand: true,
}

func handleAdminOrganizationProjectsHealthAlertRulesCreate(ctx context.Context, cmd *cli.Command) error {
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

	params := openai.AdminOrganizationProjectHealthAlertRuleNewParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Projects.Health.AlertRules.New(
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
		Operation:      "(resource) admin.organization.projects.health.alert_rules > (method) create",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:projects:health:alert-rules create",
		Transform:      transform,
	})
}

func handleAdminOrganizationProjectsHealthAlertRulesRetrieve(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("project-id") && len(unusedArgs) > 0 {
		cmd.Set("project-id", unusedArgs[0])
		unusedArgs = unusedArgs[1:]
	}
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
	_, err = client.Admin.Organization.Projects.Health.AlertRules.Get(
		ctx,
		cmd.Value("project-id").(string),
		cmd.Value("alert-rule-id").(string),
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
		Operation:      "(resource) admin.organization.projects.health.alert_rules > (method) retrieve",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:projects:health:alert-rules retrieve",
		Transform:      transform,
	})
}

func handleAdminOrganizationProjectsHealthAlertRulesUpdate(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("project-id") && len(unusedArgs) > 0 {
		cmd.Set("project-id", unusedArgs[0])
		unusedArgs = unusedArgs[1:]
	}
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

	params := openai.AdminOrganizationProjectHealthAlertRuleUpdateParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Projects.Health.AlertRules.Update(
		ctx,
		cmd.Value("project-id").(string),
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
		Operation:      "(resource) admin.organization.projects.health.alert_rules > (method) update",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:projects:health:alert-rules update",
		Transform:      transform,
	})
}

func handleAdminOrganizationProjectsHealthAlertRulesList(ctx context.Context, cmd *cli.Command) error {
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

	params := openai.AdminOrganizationProjectHealthAlertRuleListParams{}

	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	if format == "raw" {
		var res []byte
		options = append(options, option.WithResponseBodyInto(&res))
		_, err = client.Admin.Organization.Projects.Health.AlertRules.List(
			ctx,
			cmd.Value("project-id").(string),
			params,
			options...,
		)
		if err != nil {
			return err
		}
		obj := gjson.ParseBytes(res)
		return ShowJSON(obj, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) admin.organization.projects.health.alert_rules > (method) list",
			OutputKind:     outputResponse,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "admin:organization:projects:health:alert-rules list",
			Transform:      transform,
		})
	} else {
		iter := client.Admin.Organization.Projects.Health.AlertRules.ListAutoPaging(
			ctx,
			cmd.Value("project-id").(string),
			params,
			options...,
		)
		maxItems := int64(-1)
		if cmd.IsSet("max-items") {
			maxItems = cmd.Value("max-items").(int64)
		}
		return ShowJSONIterator(iter, maxItems, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) admin.organization.projects.health.alert_rules > (method) list",
			OutputKind:     outputPageItem,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "admin:organization:projects:health:alert-rules list",
			Transform:      transform,
		})
	}
}

func handleAdminOrganizationProjectsHealthAlertRulesDelete(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()
	if !cmd.IsSet("project-id") && len(unusedArgs) > 0 {
		cmd.Set("project-id", unusedArgs[0])
		unusedArgs = unusedArgs[1:]
	}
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

	params := openai.AdminOrganizationProjectHealthAlertRuleDeleteParams{}

	var res []byte
	options = append(options, option.WithResponseBodyInto(&res))
	_, err = client.Admin.Organization.Projects.Health.AlertRules.Delete(
		ctx,
		cmd.Value("project-id").(string),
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
		Operation:      "(resource) admin.organization.projects.health.alert_rules > (method) delete",
		OutputKind:     outputResponse,
		ExplicitFormat: explicitFormat,
		Format:         format,
		RawOutput:      cmd.Root().Bool("raw-output"),
		Title:          "admin:organization:projects:health:alert-rules delete",
		Transform:      transform,
	})
}
