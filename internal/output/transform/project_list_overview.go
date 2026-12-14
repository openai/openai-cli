package transform

import (
	"context"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

type listOverviewColumn struct {
	field, heading string
}

type listOverview struct {
	columns     []listOverviewColumn
	details     string
	diagnostic  string
	typedStatus bool
	validate    func(context.Context, map[string]gjson.Result) bool
}

// ListIDField uses the resource identity declared by a list overview. Other
// lists use the standard top-level id, regardless of their display order.
func ListIDField(operation string) string {
	if schema, ok := listOverviewFor(operation); ok {
		return schema.columns[0].field
	}
	return "id"
}

// Keep the first column copyable. Leave unfamiliar nested data and
// diagnostics in detail, even if the other rows could use the overview.
func projectListOverview(ctx context.Context, operation string, items []gjson.Result) (ListTableProjection, bool, error) {
	schema, ok := listOverviewFor(operation)
	if !ok {
		return ListTableProjection{}, false, nil
	}
	fields := make([]string, 0, len(schema.columns))
	table := ListTableProjection{Headers: make([]string, 0, len(schema.columns)), Rows: make([][]string, 0, len(items))}
	for _, column := range schema.columns {
		fields = append(fields, column.field)
		table.Headers = append(table.Headers, column.heading)
	}
	details := strings.Fields(schema.details)
	if schema.diagnostic != "" {
		details = append(details, schema.diagnostic)
	}
	sparse := true
	for _, item := range items {
		record, err := tableResourceFields(ctx, item, fields, details)
		if err != nil {
			return ListTableProjection{}, true, err
		}
		if record == nil {
			return ListTableProjection{}, true, nil
		}
		if record[schema.diagnostic].Type != gjson.Null {
			return ListTableProjection{}, true, nil
		}
		// A sparse row must not force populated rows out of their overview.
		sparse = sparse && sparseOverview(record, fields, details)
		id := record[fields[0]]
		if id.Type != gjson.String || id.Str == "" {
			return ListTableProjection{}, true, ctx.Err()
		}
		if schema.validate != nil && !schema.validate(ctx, record) {
			return ListTableProjection{}, true, ctx.Err()
		}
		row := make([]string, 0, len(fields))
		for _, field := range fields {
			value := record[field]
			if schema.typedStatus && field == "status" && value.Type != gjson.Null {
				// A status with a reason belongs in the labeled view.
				status, err := knownResourceFields(ctx, value, []string{"type"}, nil)
				if err != nil || status["type"].Type != gjson.String || status["type"].Str == "" {
					return ListTableProjection{}, true, err
				}
				value = status["type"]
			}
			switch value.Type {
			case gjson.Null:
				row = append(row, "-")
			case gjson.String, gjson.Number, gjson.True, gjson.False:
				row = append(row, listScalarText(value))
			default:
				return ListTableProjection{}, true, ctx.Err()
			}
		}
		table.Rows = append(table.Rows, row)
	}
	// Use all scalar columns if the overview would show only IDs.
	// Known nested records can still use the overview.
	if sparse && len(items) > 0 {
		full, err := projectDynamicListTable(ctx, operation, items)
		if err != nil {
			return ListTableProjection{}, true, err
		}
		if len(full.Headers) > 0 {
			full.Compact = &table
			return full, true, nil
		}
	}
	return table, true, ctx.Err()
}

func sparseOverview(record map[string]gjson.Result, fields, details []string) bool {
	// Preserve nullable schema fields. Only prefer a dynamic table when
	// the row has something else to display in place of missing columns.
	for _, field := range fields[1:] {
		value := record[field]
		if value.Type != gjson.Null && (value.Type != gjson.String || strings.TrimSpace(value.Str) != "") {
			return false
		}
	}
	for key := range record {
		if !slices.Contains(fields, key) && !slices.Contains(details, key) {
			return true
		}
	}
	return false
}

// A role alone can be misleading when the account has lost access.
func validUserOverview(ctx context.Context, record map[string]gjson.Result) bool {
	user := record["user"]
	if user.Type == gjson.Null {
		return true
	}
	if !user.IsObject() {
		return false
	}
	fields, err := knownResourceFields(ctx, user, strings.Fields("object id name email picture enabled banned banned_at"), nil)
	if err != nil || fields == nil {
		return false
	}
	enabled, banned := fields["enabled"].Type, fields["banned"].Type
	return (enabled == gjson.Null || enabled == gjson.True) &&
		(banned == gjson.Null || banned == gjson.False) && fields["banned_at"].Type == gjson.Null
}

// Keep unfamiliar settings and diagnostics in the labeled health rule view.
func validAlertRuleOverview(ctx context.Context, record map[string]gjson.Result) bool {
	if record["object"].Str != "health.alert_rule" || record["version"].Type != gjson.Number {
		return false
	}
	if state := record["enabled"].Type; state != gjson.True && state != gjson.False {
		return false
	}
	settings := func(value gjson.Result, fields string) map[string]gjson.Result {
		if !value.IsObject() {
			return nil
		}
		values, _ := knownResourceFields(ctx, value, strings.Fields(fields), nil)
		return values
	}
	condition := settings(record["condition"], "type threshold window_seconds status_class status_codes metric consecutive_minutes source_tier")
	if condition["type"].Str == "" || condition["threshold"].Type != gjson.Number {
		return false
	}
	notifications := settings(record["notifications"], "webhook email")
	return notifications != nil &&
		settings(record["filters"], "project_ids models service_tiers observability_tags") != nil &&
		settings(notifications["webhook"], "enabled") != nil &&
		settings(notifications["email"], "enabled org_owners project_owners addresses") != nil
}

func listOverviewFor(operation string) (listOverview, bool) {
	switch operation {
	case "(resource) admin.organization.certificates > (method) list",
		"(resource) admin.organization.projects.certificates > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"active", "ACTIVE"}},
			details: "object created_at certificate_details",
		}, true
	case "(resource) admin.organization.groups > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"group_type", "GROUP TYPE"}, {"is_scim_managed", "IS SCIM MANAGED"}},
			details: "object created_at",
		}, true
	case "(resource) admin.organization.groups.users > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"email", "EMAIL"}},
		}, true
	case "(resource) admin.organization.health.alert_rules > (method) list",
		"(resource) admin.organization.projects.health.alert_rules > (method) list":
		return listOverview{
			columns:  []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"enabled", "ENABLED"}, {"version", "VERSION"}},
			details:  "object organization_id created_at updated_at condition filters notifications",
			validate: validAlertRuleOverview,
		}, true
	case "(resource) admin.organization.invites > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"email", "EMAIL"}, {"role", "ROLE"}, {"status", "STATUS"}},
			details: "object created_at expires_at accepted_at projects",
		}, true
	case "(resource) admin.organization.projects.groups > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"group_id", "GROUP ID"}, {"group_name", "NAME"}, {"group_type", "TYPE"}},
			details: "object project_id created_at",
		}, true
	case ProjectRateLimitList:
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"model", "MODEL"}, {"max_requests_per_1_minute", "REQ/MIN"}, {"max_tokens_per_1_minute", "TOKENS/MIN"}},
			details: "object max_images_per_1_minute max_audio_megabytes_per_1_minute max_requests_per_1_day batch_1_day_max_input_tokens",
		}, true
	case "(resource) admin.organization.projects.spend_alerts > (method) list",
		"(resource) admin.organization.spend_alerts > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"threshold_amount", "THRESHOLD (CENTS)"}, {"currency", "CURRENCY"}, {"interval", "INTERVAL"}},
			details: "object notification_channel",
		}, true
	case "(resource) admin.organization.users > (method) list":
		return listOverview{
			columns:  []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"email", "EMAIL"}, {"role", "ROLE"}},
			details:  "object added_at is_default created user is_service_account is_scale_tier_authorized_purchaser is_scim_managed api_key_last_used_at technical_level developer_persona projects",
			validate: validUserOverview,
		}, true
	case "(resource) admin.organization.projects.users > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"email", "EMAIL"}, {"role", "ROLE"}},
			details: "object added_at",
		}, true
	case "(resource) audio.voice_consents > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"language", "LANGUAGE"}},
			details: "object created_at",
		}, true
	case "(resource) beta.chatkit.threads > (method) list":
		return listOverview{
			columns:     []listOverviewColumn{{"id", "ID"}, {"title", "TITLE"}, {"status", "STATUS"}},
			details:     "object created_at user",
			typedStatus: true,
		}, true
	case "(resource) containers > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"status", "STATUS"}},
			details: "object created_at last_active_at expires_after memory_limit network_policy",
		}, true
	case "(resource) containers.files > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"path", "PATH"}, {"source", "SOURCE"}, {"bytes", "BYTES"}},
			details: "object container_id created_at",
		}, true
	case "(resource) skills.versions > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"version", "VERSION"}},
			details: "object skill_id created_at description",
		}, true
	case "(resource) vector_stores.files > (method) list", "(resource) vector_stores.file_batches > (method) list_files":
		return listOverview{
			columns:    []listOverviewColumn{{"id", "ID"}, {"status", "STATUS"}, {"vector_store_id", "VECTOR STORE ID"}, {"usage_bytes", "BYTES"}},
			details:    "object created_at chunking_strategy attributes",
			diagnostic: "last_error",
		}, true
	case "(resource) videos > (method) list":
		return listOverview{
			columns:    []listOverviewColumn{{"id", "ID"}, {"model", "MODEL"}, {"status", "STATUS"}, {"progress", "PROGRESS"}},
			details:    "object created_at completed_at expires_at prompt size seconds remixed_from_video_id",
			diagnostic: "error",
		}, true
	default:
		return listOverview{}, false
	}
}
