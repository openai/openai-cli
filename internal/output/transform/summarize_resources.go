package transform

import (
	"context"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

// SummarizeResource projects known resource records without modifying API data.
// A zero summary asks the presenter to show the full value. Omitted reports
// whether the projection hides fields; presentation owns any explanatory hint.
func SummarizeResource(ctx context.Context, value gjson.Result, route Route) (gjson.Result, bool, error) {
	return summarizeResource(ctx, value, route, false)
}

func summarizeResource(ctx context.Context, value gjson.Result, route Route, table bool) (gjson.Result, bool, error) {
	if err := ctx.Err(); err != nil {
		return gjson.Result{}, false, err
	}
	if summary, hidden, err := summarizeAgentsResource(ctx, value, route); summary.Exists() || err != nil {
		return summary, hidden, err
	}
	operation, ok := strings.CutPrefix(route.Operation, "(resource) ")
	resource, method, found := strings.Cut(operation, " > (method) ")
	if !ok || !found || !(route.OutputKind == OutputResponse && (method == "retrieve" || resource == "batches" && (method == "create" || method == "cancel")) ||
		route.OutputKind == OutputPageItem && (method == "list" || resource == "vector_stores.file_batches" && method == "list_files")) ||
		!value.IsObject() || value.Get("id").Type != gjson.String || value.Get("id").Str == "" || value.Get("object").Type != gjson.String {
		return gjson.Result{}, false, nil
	}
	object := value.Get("object").Str
	var fields, omitted string
	switch {
	case object == "model" && resource == "models":
		fields = "id owned_by shutdown_date"
		omitted = "object created"
	case object == "file" && resource == "files":
		fields = "id filename purpose bytes status status_details expires_at"
		omitted = "object created_at"
	case object == "batch" && resource == "batches":
		return projectBatchMetadata(ctx, value, table)
	case object == "vector_store" && resource == "vector_stores":
		fields = "id name status file_counts usage_bytes expires_at"
		omitted = "object created_at last_active_at metadata expires_after"
		if description := value.Get("description"); table && (description.Type == gjson.String || description.Type == gjson.Null) {
			omitted += " description"
		}
	case object == "vector_store.file" && (resource == "vector_stores.files" || resource == "vector_stores.file_batches" && method == "list_files"):
		fields = "id vector_store_id status last_error usage_bytes attributes"
		omitted = "object created_at chunking_strategy"
	case object == "vector_store.files_batch" && resource == "vector_stores.file_batches" && method == "retrieve":
		fields = "id vector_store_id status file_counts"
		omitted = "object created_at"
	case object == "assistant" && resource == "beta.assistants":
		fields = "id name model description"
		omitted = "object created_at instructions metadata tools response_format temperature tool_resources top_p"
	case object == "thread.run" && resource == "beta.threads.runs":
		fields = "id status thread_id assistant_id model required_action last_error incomplete_details usage expires_at"
		omitted = "object cancelled_at completed_at created_at failed_at instructions max_completion_tokens max_prompt_tokens metadata parallel_tool_calls response_format started_at tool_choice tools truncation_strategy temperature top_p"
	default:
		return gjson.Result{}, false, nil
	}
	return selectResourceFields(ctx, value, strings.Fields(fields), strings.Fields(omitted), resourceFieldPresent, table)
}

// Return the original fields only when the record has unique, declared keys.
func knownResourceFields(ctx context.Context, value gjson.Result, fields, omitted []string) (map[string]gjson.Result, error) {
	return readResourceFields(ctx, value, fields, omitted, false)
}

// Only top-level table summaries can omit additional scalar metadata.
// Nested records, counts and explicit detail views still use exact field sets.
func tableResourceFields(ctx context.Context, value gjson.Result, fields, omitted []string) (map[string]gjson.Result, error) {
	return readResourceFields(ctx, value, fields, omitted, true)
}

func readResourceFields(ctx context.Context, value gjson.Result, fields, omitted []string, table bool) (map[string]gjson.Result, error) {
	// GJSON can read partial objects, including results preserved by the SDK.
	// Do not present a partial record as a complete resource summary.
	validJSON := gjson.Valid(value.Raw)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validJSON {
		return nil, nil
	}
	allowed := make(map[string]bool, len(fields)+len(omitted))
	for _, field := range fields {
		allowed[field] = true
	}
	for _, field := range omitted {
		allowed[field] = true
	}
	values := make(map[string]gjson.Result, len(allowed))
	valid := true
	value.ForEach(func(key, child gjson.Result) bool {
		if ctx.Err() != nil {
			return false
		}
		_, duplicate := values[key.Str]
		if duplicate || !allowed[key.Str] && !(table && listMetadata(key.Str, child)) {
			valid = false
			return false
		}
		values[key.Str] = child
		return true
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !valid {
		return nil, nil
	}
	return values, nil
}

// Only declared fields may be hidden. New fields (even null), duplicate keys,
// malformed JSON, and unfamiliar record shapes fall back to full rendering.
// Retained JSON is copied verbatim so large numbers and nested actions/errors stay intact.
func summarizeResourceFields(ctx context.Context, value gjson.Result, fields, omitted []string) (gjson.Result, bool, error) {
	return selectResourceFields(ctx, value, fields, omitted, resourceFieldPresent, false)
}

func selectResourceFields(ctx context.Context, value gjson.Result, fields, omitted []string, keep func(gjson.Result) bool, table bool) (gjson.Result, bool, error) {
	values, err := readResourceFields(ctx, value, fields, omitted, table)
	if err != nil || values == nil {
		return gjson.Result{}, false, err
	}
	var out strings.Builder
	out.WriteByte('{')
	kept := 0
	for _, key := range fields {
		if err := ctx.Err(); err != nil {
			return gjson.Result{}, false, err
		}
		field, exists := values[key]
		if !exists || !keep(field) {
			continue
		}
		if kept > 0 {
			out.WriteByte(',')
		}
		out.WriteString(strconv.Quote(key))
		out.WriteByte(':')
		out.WriteString(field.Raw)
		kept++
	}
	out.WriteByte('}')
	if err := ctx.Err(); err != nil {
		return gjson.Result{}, false, err
	}
	return gjson.Parse(out.String()), kept < len(values), nil
}

func resourceFieldPresent(value gjson.Result) bool {
	if !value.Exists() || value.Type == gjson.Null || value.Type == gjson.String && value.Str == "" {
		return false
	}
	if value.IsArray() || value.IsObject() {
		present := false
		value.ForEach(func(_, _ gjson.Result) bool { present = true; return false })
		return present
	}
	return true
}
