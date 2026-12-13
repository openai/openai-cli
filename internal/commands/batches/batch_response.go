package batches

import (
	"mime"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
)

// Inspect the entire response before using an ID for a subsequent request.
// A streaming JSON decoder can stop at the first of several documents.
type batchObjectResponse struct {
	body []byte
	http *http.Response
}

func (r *batchObjectResponse) options(opts []option.RequestOption) []option.RequestOption {
	return append(opts[:len(opts):len(opts)], option.WithResponseBodyInto(&r.body), option.WithResponseInto(&r.http))
}

func (r *batchObjectResponse) object() gjson.Result {
	// Preserve the SDK's JSON media types when requesting raw bytes.
	mediaType, _, _ := mime.ParseMediaType(r.http.Header.Get("Content-Type"))
	isJSON := strings.Contains(mediaType, "application/json") || strings.HasSuffix(mediaType, "+json")
	if !isJSON || !gjson.ValidBytes(r.body) {
		return gjson.Result{}
	}
	return gjson.ParseBytes(r.body)
}

// Get returns the first match. Other JSON readers can choose the last one.
// Compare decoded names so an escaped key cannot hide a second value.
func batchUniqueField(object gjson.Result, name string) (gjson.Result, bool) {
	var field gjson.Result
	unique := true
	object.ForEach(func(key, value gjson.Result) bool {
		if key.Str != name {
			return true
		}
		if field.Exists() {
			unique = false
			return false
		}
		field = value
		return true
	})
	return field, unique
}

// Check only fields used to decide whether work finished or succeeded.
// Missing counts still follow the normal rules for the reported status.
func batchOutcomeRepeated(batch gjson.Result) bool {
	if _, ok := batchUniqueField(batch, "status"); !ok {
		return true
	}
	counts, ok := batchUniqueField(batch, "request_counts")
	if !ok {
		return true
	}
	if counts.IsObject() {
		for _, name := range []string{"total", "completed", "failed"} {
			if _, ok := batchUniqueField(counts, name); !ok {
				return true
			}
		}
	}
	return false
}

// An empty or missing field can mean no file, but whitespace is not an ID.
func batchIDField(object gjson.Result, name string) (gjson.Result, bool) {
	id, unique := batchUniqueField(object, name)
	return id, unique && (id.Str == "" || strings.TrimSpace(id.Str) != "")
}

func batchResponseID(object gjson.Result) string {
	if !object.IsObject() {
		return ""
	}
	id, valid := batchIDField(object, "id")
	if !valid || id.Type != gjson.String {
		return ""
	}
	return id.Str
}

// Compatible servers may omit the input file, but must not contradict it.
func batchMatchesInput(batch gjson.Result, expected string) bool {
	input, valid := batchIDField(batch, "input_file_id")
	if !valid || !input.Exists() {
		return valid
	}
	return input.Type == gjson.String && input.Str != "" && (expected == "" || input.Str == expected)
}

// A missing, null or empty file ID means no file is available. A conflicting
// reference must never select a file, even when the first value is null.
func batchFileID(batch gjson.Result, selection string) (string, error) {
	value, valid := batchIDField(batch, selection+"_file_id")
	if !valid || value.Type != gjson.Null && value.Type != gjson.String {
		return "", batchError("The batch returned an invalid " + selection + " file ID. Inspect the batch response before downloading.")
	}
	return value.Str, nil
}
