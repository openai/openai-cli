package inventory

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"testing"
)

func retentionTestFamily(t *testing.T) family {
	t.Helper()
	for _, f := range families {
		if f.name == "data_retention" {
			return f
		}
	}
	t.Fatal("data_retention family is not registered")
	return family{}
}

func TestDataRetentionInventoryProjection(t *testing.T) {
	retentionTestFamily(t)
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"data_retention"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || !f.single || path != "organization/projects/proj_example/data_retention" || len(q) != 0 {
			t.Fatalf("unexpected request: family=%s path=%s query=%v", f.name, path, q)
		}
		return []byte(`{"object":"project.data_retention","type":"zero_data_retention","private":"private-value"}`), 200, nil
	})
	if !r.Complete || calls != 1 {
		t.Fatalf("complete=%v calls=%d", r.Complete, calls)
	}
	var selected *familyResult
	for i := range r.Families {
		if r.Families[i].Name == "data_retention" {
			selected = &r.Families[i]
		}
	}
	want := []map[string]any{{"object": "project.data_retention", "type": "zero_data_retention"}}
	if selected == nil || !selected.Selected || !selected.Complete || selected.Status != "complete" || selected.Pages != 1 || !reflect.DeepEqual(selected.Items, want) {
		t.Fatalf("unexpected retention result: %#v", selected)
	}
}

func TestDataRetentionInventoryValidation(t *testing.T) {
	f := retentionTestFamily(t)
	for _, kind := range []string{"organization_default", "none", "zero_data_retention", "modified_abuse_monitoring", "enhanced_zero_data_retention", "enhanced_modified_abuse_monitoring"} {
		t.Run(kind, func(t *testing.T) {
			body := fmt.Sprintf(`{"object":"project.data_retention","type":%q}`, kind)
			items, more, cursor, err := projectPage([]byte(body), f, "proj_example", nil)
			if err != nil || more || cursor != "" || len(items) != 1 || items[0]["type"] != kind {
				t.Fatalf("valid type rejected: items=%v more=%v cursor=%q err=%v", items, more, cursor, err)
			}
		})
	}
	invalid := map[string]string{
		"missing object":    `{"type":"none"}`,
		"wrong object":      `{"object":"other","type":"none"}`,
		"missing type":      `{"object":"project.data_retention"}`,
		"null type":         `{"object":"project.data_retention","type":null}`,
		"numeric type":      `{"object":"project.data_retention","type":1}`,
		"unknown type":      `{"object":"project.data_retention","type":"future"}`,
		"duplicate type":    `{"object":"project.data_retention","type":"none","type":"zero_data_retention"}`,
		"duplicate object":  `{"object":"project.data_retention","object":"other","type":"none"}`,
		"array root":        `[]`,
		"trailing document": `{"object":"project.data_retention","type":"none"}{}`,
	}
	for name, body := range invalid {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(body), f, "proj_example", nil); err == nil {
				t.Fatal("invalid retention settings accepted")
			}
		})
	}
}
