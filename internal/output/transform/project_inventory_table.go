package transform

import (
	"context"

	"github.com/tidwall/gjson"
)

func projectInventoryTable(ctx context.Context, resource string, items []gjson.Result) (ListTableProjection, error) {
	var object string
	var headers, fields []string
	var showKeyStatus bool
	switch resource {
	case adminAPIKeyResource:
		object = "organization.admin_api_key"
		headers = []string{"NAME", "OWNER", "MASKED KEY", "ADMIN KEY ID"}
		fields = []string{"object", "id", "name", "owner", "redacted_value", "created_at", "expires_at", "last_used_at"}
	case projectAPIKeyResource:
		object = "organization.project.api_key"
		headers = []string{"NAME", "OWNER", "MASKED KEY", "KEY ID"}
		fields = []string{"object", "id", "name", "owner", "redacted_value", "created_at", "expires_at", "last_used_at", "owner_project_access", "status", "deleted_at", "spend_limit"}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return ListTableProjection{}, err
			}
			if item.Get("status").Exists() {
				showKeyStatus = true
				headers = []string{"NAME", "OWNER", "MASKED KEY", "KEY STATUS", "KEY ID"}
				break
			}
		}
	case projectServiceAccountResource:
		object = "organization.project.service_account"
		headers = []string{"NAME", "ROLE", "ACCOUNT ID"}
		fields = []string{"object", "id", "name", "role", "created_at"}
	default:
		return ListTableProjection{}, ctx.Err()
	}
	table := ListTableProjection{Headers: headers, ProtectedColumn: len(headers) - 1}
	for _, item := range items {
		record, err := tableResourceFields(ctx, item, fields, nil)
		if err != nil || record["object"].Str != object || record["id"].Type != gjson.String ||
			record["id"].Str == "" || !optionalInventoryString(record["name"]) ||
			!inventoryTimestamps(record, "created_at", "expires_at", "last_used_at") {
			return ListTableProjection{}, err
		}
		id, name := record["id"].Str, record["name"].Str
		if name == "" {
			name = "-"
		}
		if resource == projectServiceAccountResource {
			role := record["role"]
			if role.Type != gjson.String || role.Str == "" {
				return ListTableProjection{}, ctx.Err()
			}
			table.Rows = append(table.Rows, []string{name, role.Str, id})
			continue
		}
		mask := record["redacted_value"]
		if !optionalInventoryString(mask) {
			return ListTableProjection{}, ctx.Err()
		}
		ownerLabel := adminKeyOwnerLabel
		if resource == projectAPIKeyResource {
			// An active credential alone is not evidence the owner has access.
			if access := record["owner_project_access"]; access.Exists() && access.Str != "active" {
				return ListTableProjection{}, ctx.Err()
			}
			// Keep revocation times and configured spending limits visible in detail.
			if record["deleted_at"].Type != gjson.Null || record["spend_limit"].Type != gjson.Null {
				return ListTableProjection{}, ctx.Err()
			}
			ownerLabel = projectKeyOwnerLabel
		}
		owner, ok, err := ownerLabel(ctx, record["owner"])
		if err != nil || !ok {
			return ListTableProjection{}, err
		}
		masked := "-"
		if mask.Type == gjson.String {
			masked = keyInventoryMask
		}
		if showKeyStatus {
			label := "-"
			if status := record["status"]; status.Exists() {
				if status.Str != "active" && status.Str != "inactive" {
					return ListTableProjection{}, ctx.Err()
				}
				label = status.Str
			}
			table.Rows = append(table.Rows, []string{name, owner, masked, label, id})
		} else {
			table.Rows = append(table.Rows, []string{name, owner, masked, id})
		}
	}
	return table, ctx.Err()
}

func projectKeyOwnerLabel(ctx context.Context, owner gjson.Result) (string, bool, error) {
	if owner.Type == gjson.Null {
		return "-", true, ctx.Err()
	}
	fields, err := knownResourceFields(ctx, owner, []string{"type", "user", "service_account"}, nil)
	if err != nil || fields == nil {
		return "", false, err
	}
	kind := fields["type"].Str
	if kind != "user" && kind != "service_account" {
		return "", false, ctx.Err()
	}
	other := "user"
	if kind == "user" {
		other = "service_account"
	}
	if !fields[kind].IsObject() || fields[other].Type != gjson.Null {
		return "", false, ctx.Err()
	}
	details := []string{"name", "id", "created_at", "role"}
	if kind == "user" {
		details = append(details, "email")
	}
	identity, err := knownResourceFields(ctx, fields[kind], details, nil)
	if err != nil || identity == nil || !inventoryTimestamps(identity, "created_at") {
		return "", false, err
	}
	for _, key := range []string{"name", "id", "email", "role"} {
		if !optionalInventoryString(identity[key]) {
			return "", false, ctx.Err()
		}
	}
	for _, key := range []string{"name", "id"} {
		if label := identity[key].Str; label != "" {
			return label, true, ctx.Err()
		}
	}
	return "", false, ctx.Err()
}

func adminKeyOwnerLabel(ctx context.Context, owner gjson.Result) (string, bool, error) {
	if owner.Type == gjson.Null {
		return "-", true, ctx.Err()
	}
	if !owner.IsObject() {
		return "", false, ctx.Err()
	}
	fields, err := knownResourceFields(ctx, owner, []string{"type", "object", "id", "name", "created_at", "role"}, nil)
	if err != nil || fields == nil {
		return "", false, err
	}
	// The Admin API also returns service-account owners in its flat owner shape.
	kind, object := fields["type"], fields["object"]
	if kind.Exists() && kind.Str != "user" && kind.Str != "service_account" {
		return "", false, ctx.Err()
	}
	if object.Exists() && object.Str != "organization.user" && object.Str != "organization.service_account" {
		return "", false, ctx.Err()
	}
	if kind.Exists() && object.Exists() && object.Str != "organization."+kind.Str {
		return "", false, ctx.Err()
	}
	if role := fields["role"]; role.Exists() && role.Str != "owner" && !(role.Str == "member" && (kind.Str == "service_account" || object.Str == "organization.service_account")) {
		return "", false, ctx.Err()
	}
	if !optionalInventoryString(fields["name"]) || !optionalInventoryString(fields["id"]) || !inventoryTimestamps(fields, "created_at") {
		return "", false, ctx.Err()
	}
	if name := fields["name"].Str; name != "" {
		return name, true, ctx.Err()
	}
	if id := fields["id"].Str; id != "" {
		return id, true, ctx.Err()
	}
	return "-", true, ctx.Err()
}

func optionalInventoryString(value gjson.Result) bool {
	return value.Type == gjson.String || value.Type == gjson.Null
}

func inventoryTimestamps(record map[string]gjson.Result, fields ...string) bool {
	for _, field := range fields {
		value := record[field]
		if value.Type == gjson.Null {
			continue
		}
		if value.Type != gjson.Number {
			return false
		}
		if _, ok := parseUnixTimestamp(value.Raw, false); !ok {
			return false
		}
	}
	return true
}
