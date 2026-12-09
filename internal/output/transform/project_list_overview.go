package transform

import (
	"context"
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
}

// ListIDField uses the resource identity declared by a list overview. Other
// lists use the standard top-level id, regardless of their display order.
func ListIDField(operation string) string {
	if schema, ok := listOverviewFor(operation); ok {
		return schema.columns[0].field
	}
	return "id"
}

// Keep the first column copyable. Only omit fields declared by the endpoint's
// schema. Unknown fields and error details use the existing labeled view.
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
	for _, item := range items {
		record, err := knownResourceFields(ctx, item, fields, details)
		if err != nil {
			return ListTableProjection{}, true, err
		}
		if record == nil {
			// The existing renderer can still show scalar extensions in full.
			return ListTableProjection{}, false, nil
		}
		id := record[fields[0]]
		if id.Type != gjson.String || id.Str == "" || record[schema.diagnostic].Type != gjson.Null {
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
	return table, true, ctx.Err()
}

func listOverviewFor(operation string) (listOverview, bool) {
	switch operation {
	case "(resource) admin.organization.certificates > (method) list",
		"(resource) admin.organization.projects.certificates > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"active", "ACTIVE"}},
			details: "object created_at certificate_details",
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
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"email", "EMAIL"}, {"role", "ROLE"}},
			details: "object added_at is_default created user is_service_account is_scale_tier_authorized_purchaser is_scim_managed api_key_last_used_at technical_level developer_persona projects",
		}, true
	case "(resource) admin.organization.projects.users > (method) list":
		return listOverview{
			columns: []listOverviewColumn{{"id", "ID"}, {"name", "NAME"}, {"email", "EMAIL"}, {"role", "ROLE"}},
			details: "object added_at",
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
