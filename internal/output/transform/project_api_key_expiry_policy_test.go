package transform

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestAPIKeyExpiryPolicyPreservesUnrecognizedResponses(t *testing.T) {
	project := Select(Route{"(resource) admin.organization.projects.api_key_expiry_policy > (method) retrieve", OutputResponse})
	for _, raw := range []string{
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":null}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":60,"effective_max_expiry_seconds":null}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":null,"new_field":true}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":null,"effective_max_expiry_seconds":{"value":1,"source":"organization"}}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":{"value":0,"source":"organization"}}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":{"value":60,"source":"other"}}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":{"value":60,"source":"project"}}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":30,"effective_max_expiry_seconds":{"value":60,"source":"project"}}`,
		`{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":{"value":60,"value":30,"source":"organization"}}`,
	} {
		got, err := project(t.Context(), gjson.Parse(raw))
		if err != nil || got.Raw != raw {
			t.Errorf("projected %s as %s (%v), want the original response", raw, got.Raw, err)
		}
	}
}
