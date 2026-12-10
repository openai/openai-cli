package transform

import (
	"context"
	"strconv"

	"github.com/tidwall/gjson"
)

func projectRoleListTable(ctx context.Context, items []gjson.Result, assignments bool) (ListTableProjection, error) {
	fields := []string{"name", "id", "resource_type", "predefined_role", "permissions"}
	details := []string{"object", "description"}
	table := ListTableProjection{Headers: []string{"NAME", "ROLE ID", "RESOURCE", "KIND", "PERMISSIONS"}, ProtectedColumn: 1}
	if assignments {
		fields = append(fields, "assignment_sources")
		details = append(details, "created_at", "created_by", "created_by_user_obj", "metadata", "updated_at")
		table.Headers = append(table.Headers, "SOURCES")
	}
	for _, item := range items {
		values, err := tableResourceFields(ctx, item, fields, details)
		if err != nil {
			return ListTableProjection{}, err
		}
		if !roleListDetailsValid(values) {
			return ListTableProjection{}, nil
		}
		row := make([]string, 0, len(fields))
		for _, field := range fields[:3] {
			value := values[field]
			if value.Type != gjson.String || value.Str == "" {
				return ListTableProjection{}, nil
			}
			row = append(row, value.Str)
		}
		switch values["predefined_role"].Type {
		case gjson.True:
			row = append(row, "Predefined")
		case gjson.False:
			row = append(row, "Custom")
		default:
			return ListTableProjection{}, nil
		}
		permissions, ok := roleListCount(ctx, values["permissions"], gjson.String)
		if err := ctx.Err(); err != nil || !ok {
			return ListTableProjection{}, err
		}
		row = append(row, permissions)
		if assignments {
			sources, ok := roleListCount(ctx, values["assignment_sources"], gjson.JSON)
			if err := ctx.Err(); err != nil || !ok {
				return ListTableProjection{}, err
			}
			row = append(row, sources)
		}
		table.Rows = append(table.Rows, row)
	}
	return table, ctx.Err()
}

func roleListDetailsValid(values map[string]gjson.Result) bool {
	if values == nil {
		return false
	}
	if object := values["object"]; object.Type != gjson.Null && object.Str != "role" {
		return false
	}
	if description := values["description"]; description.Type != gjson.Null && description.Type != gjson.String {
		return false
	}
	for _, field := range []string{"created_at", "updated_at"} {
		if value := values[field]; value.Type != gjson.Null && value.Type != gjson.Number {
			return false
		}
	}
	if creator := values["created_by"]; creator.Type != gjson.Null && creator.Type != gjson.String {
		return false
	}
	for _, field := range []string{"created_by_user_obj", "metadata"} {
		if value := values[field]; value.Type != gjson.Null && !value.IsObject() {
			return false
		}
	}
	return true
}

// Null or absent data says nothing about how access was granted.
func roleListCount(ctx context.Context, value gjson.Result, itemType gjson.Type) (string, bool) {
	if value.Type == gjson.Null {
		return "-", true
	}
	if !value.IsArray() {
		return "", false
	}
	count := 0
	valid := true
	value.ForEach(func(_, item gjson.Result) bool {
		valid = item.Type == itemType && (itemType != gjson.JSON || item.IsObject())
		if !valid || ctx.Err() != nil {
			return false
		}
		count++
		return true
	})
	return strconv.Itoa(count), valid
}
