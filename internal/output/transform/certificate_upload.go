package transform

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// CertificateUpload separates the upload from the optional organization activation
// state. Leave unfamiliar or ambiguous records on the full readable path.
func CertificateUpload(ctx context.Context, value gjson.Result, route Route) (gjson.Result, error) {
	if route.Operation != "(resource) admin.organization.certificates > (method) create" || route.OutputKind != OutputResponse {
		return gjson.Result{}, nil
	}
	object, id, active := value.Get("object").Str, value.Get("id"), value.Get("active")
	name, created, info := value.Get("name"), value.Get("created_at"), value.Get("certificate_details")
	if (object != "certificate" && object != "organization.certificate") || strings.TrimSpace(id.Str) == "" || !utf8.ValidString(id.Str) ||
		active.Exists() && active.Type != gjson.True && active.Type != gjson.False ||
		name.Type != gjson.String && name.Type != gjson.Null || created.Exists() && created.Type != gjson.Number ||
		info.Exists() && !info.IsObject() {
		return gjson.Result{}, nil
	}
	if info.Exists() {
		fields, err := knownResourceFields(ctx, info, []string{"valid_at", "expires_at", "content"}, nil)
		if err != nil || fields == nil {
			return gjson.Result{}, err
		}
		for key, field := range fields {
			if key == "content" && field.Type != gjson.String || key != "content" && field.Type != gjson.Number {
				return gjson.Result{}, nil
			}
		}
	}
	details, _, err := selectResourceFields(ctx, value, []string{"name", "created_at", "certificate_details"},
		[]string{"object", "id", "active"}, resourceFieldPresent, false)
	if err != nil || !details.Exists() {
		return gjson.Result{}, err
	}
	return ProjectRecordTimestamps(ctx, value, details, route)
}
