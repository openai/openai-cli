package inventory

import (
	"context"
	"net/url"
	"reflect"
	"testing"
)

const modelPermissionFixture = `{"object":"project.model_permissions","mode":"allow_list","model_ids":["gpt-4o","ft:gpt-4o:org:demo"],"unknown":"private-value"}`

func modelPermissionTestFamily(t *testing.T) family {
	t.Helper()
	for _, f := range families {
		if f.name == "model_permissions" {
			return f
		}
	}
	t.Fatal("model_permissions family is not registered")
	return family{}
}

func TestModelPermissionInventoryProjection(t *testing.T) {
	modelPermissionTestFamily(t)
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"model_permissions"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || !f.single || path != "organization/projects/proj_example/model_permissions" || len(q) != 0 {
			t.Fatalf("unexpected request: family=%s path=%s query=%v", f.name, path, q)
		}
		return []byte(modelPermissionFixture), 200, nil
	})
	if !r.Complete || calls != 1 {
		t.Fatalf("complete=%v calls=%d", r.Complete, calls)
	}
	var selected *familyResult
	for i := range r.Families {
		if r.Families[i].Name == "model_permissions" {
			selected = &r.Families[i]
		}
	}
	want := []map[string]any{{"object": "project.model_permissions", "mode": "allow_list", "model_ids": []string{"gpt-4o", "ft:gpt-4o:org:demo"}}}
	if selected == nil || !selected.Selected || !selected.Complete || selected.Status != "complete" || selected.Pages != 1 || !reflect.DeepEqual(selected.Items, want) {
		t.Fatalf("unexpected model permissions result: %#v", selected)
	}
}

func TestModelPermissionInventoryValidation(t *testing.T) {
	f := modelPermissionTestFamily(t)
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
