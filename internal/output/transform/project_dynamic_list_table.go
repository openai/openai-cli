package transform

import (
	"context"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// Arbitrary lists share columns across records. Keep every scalar, including
// unfamiliar fields, and distinguish absent values from explicit JSON null.
// The renderer requests labeled output when the full values cannot fit.
func projectDynamicListTable(ctx context.Context, operation string, items []gjson.Result) (ListTableProjection, error) {
	if operation == "(resource) models > (method) list" || len(items) == 0 {
		return ListTableProjection{}, nil
	}
	table := ListTableProjection{FullValues: true}
	columns := make(map[string]struct{})
	fieldRows := make([]map[string]string, 0, len(items))
	minFields := 0
	route := Route{Operation: operation, OutputKind: OutputPageItem}
	readable := Select(route)
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return ListTableProjection{}, err
		}
		if item.IsObject() != items[0].IsObject() || !gjson.Valid(item.Raw) {
			return ListTableProjection{}, ctx.Err()
		}
		// Tables and labeled records use the same readable representation.
		// In particular, keep encoded media out of table cells at any width.
		item, err := readable(ctx, item)
		if err != nil {
			return ListTableProjection{}, err
		}
		fields, err := dynamicListFields(ctx, item, route)
		if err != nil || len(fields) == 0 {
			return ListTableProjection{}, err
		}
		if len(fieldRows) == 0 || len(fields) < minFields {
			minFields = len(fields)
		}
		fieldRows = append(fieldRows, fields)
		for key := range fields {
			columns[key] = struct{}{}
		}
	}
	// A row with more gaps than values reads better as labels. This also
	// bounds the size of the rectangular table for unrelated record shapes.
	if len(columns)-minFields > minFields {
		return ListTableProjection{}, ctx.Err()
	}
	keys := make([]string, 0, len(columns))
	for key := range columns {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(left, right string) int {
		if order := listColumnRank(left) - listColumnRank(right); order != 0 {
			return order
		}
		return strings.Compare(left, right)
	})
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		label := strings.ToUpper(strings.ReplaceAll(key, "_", " "))
		if seen[label] || strings.TrimSpace(label) == "" {
			return ListTableProjection{}, ctx.Err()
		}
		seen[label] = true
		table.Headers = append(table.Headers, label)
	}
	for _, fields := range fieldRows {
		if err := ctx.Err(); err != nil {
			return ListTableProjection{}, err
		}
		row := make([]string, len(keys))
		for col, key := range keys {
			value, present := fields[key]
			if !present {
				value = "-"
			}
			row[col] = value
		}
		table.Rows = append(table.Rows, row)
	}
	if err := ctx.Err(); err != nil {
		return ListTableProjection{}, err
	}
	return table, nil
}

func listColumnRank(key string) int {
	switch {
	case key == "id":
		return 0
	case key == "name" || key == "filename" || key == "title":
		return 1
	case strings.HasSuffix(key, "_id") || strings.HasSuffix(key, "_name"):
		return 2
	case key == "status" || key == "type" || key == "role":
		return 3
	default:
		return 4
	}
}

func dynamicListFields(ctx context.Context, item gjson.Result, route Route) (map[string]string, error) {
	if !item.IsObject() {
		if item.Type == gjson.JSON {
			return nil, nil
		}
		return map[string]string{"value": listScalarText(item)}, nil
	}
	source := item
	// Apply the same approved field omissions as labeled readable output.
	// Unknown fields leave the original record available for projection.
	summary, _, err := summarizeResource(ctx, item, route, true)
	if err != nil {
		return nil, err
	}
	if summary.Exists() {
		item = summary
	}
	item, err = ProjectRecordTimestamps(ctx, source, item, route)
	if err != nil {
		return nil, err
	}
	fields := make(map[string]string)
	valid := true
	item.ForEach(func(k, v gjson.Result) bool {
		key := k.Str
		if _, duplicate := fields[key]; duplicate || (v.Type != gjson.Null && listDetailField(key)) {
			valid = false
			return false
		}
		if summary.Exists() && (key == "file_counts" || key == "usage") {
			var label, total string
			label, total, valid, err = listCountTotal(ctx, key, v)
			if valid {
				fields[strings.ToLower(label)] = total
			}
			return valid && err == nil
		}
		if v.Type == gjson.JSON {
			valid = false
			return false
		}
		fields[key] = listScalarText(v)
		return ctx.Err() == nil
	})
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, ctx.Err()
	}
	return fields, ctx.Err()
}

func listScalarText(value gjson.Result) string {
	if value.Type == gjson.String {
		return value.Str
	}
	return value.Raw // Preserve large integers, decimals, booleans and null.
}

// A compact table selects known columns. Additional scalar metadata stays
// available in explicit output. Never guess at nested shapes or hide a new
// diagnostic, credential, or access change behind a successful-looking row.
func listMetadata(key string, value gjson.Result) bool {
	if value.Type == gjson.JSON || key == "" || listDetailField(key) {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	for word := range strings.SplitSeq(key, "_") {
		switch word {
		case "", "reason", "detail", "details", "message", "failed", "failure", "failures",
			"shutdown", "disabled", "enabled", "revoked", "deleted", "blocked", "denied", "suspended",
			"access", "active", "expired", "banned", "permission", "permissions", "state", "status", "limit", "limits":
			return false
		}
	}
	return true
}

// Keep diagnostics and credential-bearing fields together in labeled output.
func listDetailField(key string) bool {
	for word := range strings.SplitSeq(strings.ToLower(key), "_") {
		switch word {
		case "error", "errors", "warning", "warnings", "action", "actions", "incomplete",
			"key", "keys", "secret", "password", "credentials", "credential", "token",
			"cookie", "authorization", "value", "url", "pem", "certificate", "content", "instructions", "prompt":
			return true
		}
	}
	return false
}

// These nested summaries have a single useful total. Any failed, cancelled,
// pending, or unfamiliar counter keeps the complete summary in labeled output.
func listCountTotal(ctx context.Context, key string, counts gjson.Result) (string, string, bool, error) {
	fields := []string{"prompt_tokens", "completion_tokens"}
	total, label := "total_tokens", "TOKENS"
	if key == "file_counts" {
		fields = []string{"in_progress", "completed", "failed", "cancelled"}
		total, label = "total", "FILES"
	}
	values, err := knownResourceFields(ctx, counts, fields, []string{total})
	if err != nil || values == nil || !counts.IsObject() {
		return "", "", false, err
	}
	remaining, ok := listTableUnsignedInteger(values[total])
	if !ok {
		return "", "", false, nil
	}
	for _, field := range fields {
		count, ok := listTableUnsignedInteger(values[field])
		if !ok || count > remaining || key == "file_counts" && field != "completed" && count != 0 {
			return "", "", false, nil
		}
		remaining -= count
	}
	return label, values[total].Raw, remaining == 0, nil
}
