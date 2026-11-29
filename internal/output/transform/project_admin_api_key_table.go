package transform

import (
	"context"

	"github.com/tidwall/gjson"
)

func projectAdminAPIKeyTable(ctx context.Context, items []gjson.Result) (ListTableProjection, error) {
	// Keep the key marker as wide as its header so it cannot truncate.
	table := ListTableProjection{
		Headers:         []string{"NAME", "OWNER", "MASKED KEY", "ADMIN KEY ID"},
		ProtectedColumn: 3,
		Rows:            make([][]string, 0, len(items)),
	}
	fields := []string{"object", "id", "name", "owner", "redacted_value", "created_at", "expires_at", "last_used_at"}
	for _, item := range items {
		if !item.IsObject() {
			return ListTableProjection{}, ctx.Err()
		}
		record, err := knownResourceFields(ctx, item, fields, nil)
		if err != nil || record == nil {
			return ListTableProjection{}, err
		}
		id, name, mask := record["id"], record["name"], record["redacted_value"]
		if record["object"].Str != "organization.admin_api_key" || id.Type != gjson.String || id.Str == "" ||
			!optionalInventoryString(name) || !optionalInventoryString(mask) ||
			!inventoryTimestamps(record, "created_at", "expires_at", "last_used_at") {
			return ListTableProjection{}, ctx.Err()
		}
		owner, ok, err := adminKeyOwnerLabel(ctx, record["owner"])
		if err != nil || !ok {
			return ListTableProjection{}, err
		}
		masked := "-"
		if mask.Type == gjson.String {
			masked = keyInventoryMask
		}
		label := name.Str
		if label == "" {
			label = "-"
		}
		table.Rows = append(table.Rows, []string{label, owner, masked, id.Str})
	}
	return table, ctx.Err()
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
	for key, value := range map[string]string{"type": "user", "object": "organization.user", "role": "owner"} {
		if field := fields[key]; field.Exists() && (field.Type != gjson.String || field.Str != value) {
			return "", false, ctx.Err()
		}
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
