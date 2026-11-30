package transform

import (
	"context"
	"strings"

	"github.com/tidwall/gjson"
)

// ResponseAnswer is the compact view of a completed response with one plain answer.
// Details retains the response fields other than the answer's envelope and identity.
type ResponseAnswer struct {
	Text, Model, ID string
	Details         gjson.Result
}

// ProjectResponseAnswer leaves richer or ambiguous responses with the full
// readable renderer. This keeps citations, tools, and abnormal states visible.
func ProjectResponseAnswer(ctx context.Context, value gjson.Result, route Route) (ResponseAnswer, error) {
	var result ResponseAnswer
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if route != (Route{"(resource) responses > (method) create", OutputResponse}) ||
		!value.IsObject() || value.Get("object").Str != "response" || value.Get("status").Str != "completed" ||
		value.Get("error").Type != gjson.Null || value.Get("incomplete_details").Type != gjson.Null || !gjson.Valid(value.Raw) {
		return result, ctx.Err()
	}
	if config := value.Get("text"); config.Type != gjson.Null && !batchKnownFields(config, "format verbosity") {
		return result, ctx.Err()
	}
	if format := value.Get("text.format"); format.Type != gjson.Null &&
		(!batchKnownFields(format, "type") || format.Get("type").Str != "text") {
		return result, ctx.Err()
	}
	id, model, output := value.Get("id"), value.Get("model"), value.Get("output")
	if id.Type != gjson.String || strings.TrimSpace(id.Str) == "" ||
		model.Type != gjson.String || strings.TrimSpace(model.Str) == "" || !output.IsArray() {
		return result, ctx.Err()
	}
	// Check keys before filtering. A duplicate must not silently disappear or
	// turn a response with conflicting values into an ordinary answer.
	seen := make(map[string]bool)
	valid := true
	value.ForEach(func(key, _ gjson.Result) bool {
		valid = !seen[key.Str]
		seen[key.Str] = true
		return valid && ctx.Err() == nil
	})
	if !valid || ctx.Err() != nil {
		return result, ctx.Err()
	}
	var text string
	output.ForEach(func(_, item gjson.Result) bool {
		if ctx.Err() != nil {
			return false
		}
		if emptyResponseReasoning(item) {
			return true
		}
		if text != "" {
			valid = false
			return false
		}
		text = plainResponseText(item)
		valid = text != ""
		return valid
	})
	if !valid || text == "" || ctx.Err() != nil {
		return result, ctx.Err()
	}
	details := streamResidual(value, nil, "id", "model", "object", "status", "output", "error", "incomplete_details")
	details, err := ProjectRecordTimestamps(ctx, value, details, route)
	if err != nil {
		return result, err
	}
	return ResponseAnswer{Text: text, Model: model.Str, ID: id.Str, Details: details}, ctx.Err()
}

func plainResponseText(item gjson.Result) string {
	if item.Get("type").Str != "message" || item.Get("role").Str != "assistant" ||
		!batchKnownFields(item, "id type status phase role content") {
		return ""
	}
	id, status, phase := item.Get("id"), item.Get("status"), item.Get("phase")
	if id.Type != gjson.Null && id.Type != gjson.String || status.Exists() && status.Str != "completed" ||
		!isResponseAnswerPhase(phase) {
		return ""
	}
	content := item.Get("content")
	part := content.Get("0")
	if !content.IsArray() || content.Get("1").Exists() || part.Get("type").Str != "output_text" ||
		!batchKnownFields(part, "type text annotations logprobs") || !emptyOptionalArray(part.Get("annotations")) ||
		!emptyOptionalArray(part.Get("logprobs")) {
		return ""
	}
	text := part.Get("text")
	if text.Type != gjson.String || strings.TrimSpace(text.Str) == "" {
		return ""
	}
	return text.Str
}

func isResponseAnswerPhase(phase gjson.Result) bool {
	return phase.Type == gjson.Null || phase.Str == "final_answer"
}

func emptyResponseReasoning(item gjson.Result) bool {
	if item.Get("type").Str != "reasoning" || !batchKnownFields(item, "id type status summary content encrypted_content") {
		return false
	}
	id, status, encrypted := item.Get("id"), item.Get("status"), item.Get("encrypted_content")
	return (id.Type == gjson.Null || id.Type == gjson.String) && (status.Type == gjson.Null || status.Str == "completed") &&
		emptyOptionalArray(item.Get("summary")) && emptyOptionalArray(item.Get("content")) &&
		(encrypted.Type == gjson.Null || encrypted.Type == gjson.String && encrypted.Str == "")
}

func emptyOptionalArray(value gjson.Result) bool {
	return value.Type == gjson.Null || value.IsArray() && !value.Get("0").Exists()
}
