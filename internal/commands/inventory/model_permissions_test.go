package inventory

import (
	"reflect"
	"testing"
)

const modelPermissionFixture = `{"object":"project.model_permissions","mode":"allow_list","model_ids":["gpt-4o","ft:gpt-4o:org:demo"],"unknown":"private-value"}`

func TestModelPermissionInventoryProjection(t *testing.T) {
	want := []map[string]any{{"object": "project.model_permissions", "mode": "allow_list", "model_ids": []string{"gpt-4o", "ft:gpt-4o:org:demo"}}}
	checkSettingProjection(t, "model_permissions", "model_permissions", modelPermissionFixture, want)
}

func TestModelPermissionInventoryValidation(t *testing.T) {
	f := testFamily("model_permissions")
	empty := `{"object":"project.model_permissions","mode":"deny_list","model_ids":[]}`
	items, more, cursor, err := projectPage([]byte(empty), f, "proj_example", []string{"private-value"})
	want := []map[string]any{{"object": "project.model_permissions", "mode": "deny_list", "model_ids": []string{}}}
	if err != nil || more || cursor != "" || !reflect.DeepEqual(items, want) {
		t.Fatalf("empty policy rejected: items=%#v more=%v cursor=%q err=%v", items, more, cursor, err)
	}
	cases := map[string]string{
		"missing object":        `{"mode":"allow_list","model_ids":[]}`,
		"wrong object":          `{"object":"other","mode":"allow_list","model_ids":[]}`,
		"unknown mode":          `{"object":"project.model_permissions","mode":"other","model_ids":[]}`,
		"missing ids":           `{"object":"project.model_permissions","mode":"allow_list"}`,
		"null ids":              `{"object":"project.model_permissions","mode":"allow_list","model_ids":null}`,
		"non-string id":         `{"object":"project.model_permissions","mode":"allow_list","model_ids":[42]}`,
		"null id":               `{"object":"project.model_permissions","mode":"allow_list","model_ids":[null]}`,
		"empty id":              `{"object":"project.model_permissions","mode":"allow_list","model_ids":[""]}`,
		"unsafe id":             `{"object":"project.model_permissions","mode":"allow_list","model_ids":["unsafe/path"]}`,
		"credential reflection": `{"object":"project.model_permissions","mode":"allow_list","model_ids":["private-value"]}`,
		"duplicate mode":        `{"object":"project.model_permissions","mode":"allow_list","mode":"deny_list","model_ids":[]}`,
		"trailing value":        `{"object":"project.model_permissions","mode":"allow_list","model_ids":[]} {}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(body), f, "proj_example", []string{"private-value"}); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
}
