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

// Check decoded names, including escaped keys. Missing fields are unambiguous
// because a batch can legitimately omit an optional file ID.
func batchIDField(object gjson.Result, name string) (gjson.Result, bool) {
	var id gjson.Result
	unique := true
	object.ForEach(func(key, value gjson.Result) bool {
		if key.Str != name {
			return true
		}
		if id.Exists() {
			unique = false
			return false
		}
		id = value
		return true
	})
	return id, unique
}

func batchResponseID(object gjson.Result) string {
	if !object.IsObject() {
		return ""
	}
	id, unique := batchIDField(object, "id")
	if !unique || id.Type != gjson.String {
		return ""
	}
	return id.Str
}

// A missing, null or empty file ID means no file is available. A conflicting
// reference must never select a file, even when the first value is null.
func batchFileID(batch gjson.Result, selection string) (string, error) {
	value, unique := batchIDField(batch, selection+"_file_id")
	if !unique || value.Type != gjson.Null && value.Type != gjson.String {
		return "", batchError("The batch returned an invalid " + selection + " file ID. Inspect the batch response before downloading.")
	}
	return value.Str, nil
}
