package transform

import (
	"context"

	"github.com/tidwall/gjson"
)

// ProjectFileMetadata preserves complete file records and formats known timestamps.
// Machine output never calls this presentation-only projection.
func ProjectFileMetadata(ctx context.Context, value gjson.Result) (gjson.Result, error) {
	if err := ctx.Err(); err != nil {
		return gjson.Result{}, err
	}
	if !value.IsObject() || value.Get("object").Str != "file" {
		return value, ctx.Err()
	}
	return ProjectRecordTimestamps(ctx, value, value, Route{"(resource) files > (method) retrieve", OutputResponse})
}
