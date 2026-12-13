package inventory

import (
	"context"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const hostedFixture = `{"file_search":{"enabled":true,"private":"private-value"},"web_search":{"enabled":false},"image_generation":{"enabled":true},"mcp":{"enabled":false},"code_interpreter":{"enabled":true},"future_tool":{"enabled":true,"secret":"private-value"}}`

func hostedTestFamily(t *testing.T) family {
	t.Helper()
	for _, f := range families {
		if f.name == "hosted_tools" {
			return f
		}
	}
	t.Fatal("hosted_tools family is not registered")
	return family{}
}

func TestHostedToolInventoryProjection(t *testing.T) {
	hostedTestFamily(t)
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"hosted_tools"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || !f.single || path != "organization/projects/proj_example/hosted_tool_permissions" || len(q) != 0 {
			t.Fatalf("unexpected request: family=%s path=%s query=%v", f.name, path, q)
		}
		return []byte(hostedFixture), 200, nil
	})
	if !r.Complete || calls != 1 {
		t.Fatalf("complete=%v calls=%d", r.Complete, calls)
	}
	var selected *familyResult
	for i := range r.Families {
		if r.Families[i].Name == "hosted_tools" {
			selected = &r.Families[i]
		}
	}
	want := []map[string]any{{
		"file_search":      map[string]any{"enabled": true},
		"web_search":       map[string]any{"enabled": false},
		"image_generation": map[string]any{"enabled": true},
		"mcp":              map[string]any{"enabled": false},
		"code_interpreter": map[string]any{"enabled": true},
	}}
	if selected == nil || !selected.Selected || !selected.Complete || selected.Status != "complete" || selected.Pages != 1 || !reflect.DeepEqual(selected.Items, want) {
		t.Fatalf("unexpected hosted tools result: %#v", selected)
	}
}

func TestHostedToolInventoryRejectsMalformedSettings(t *testing.T) {
	f := hostedTestFamily(t)
	cases := map[string]string{
		"missing tool":     strings.Replace(hostedFixture, `"mcp":{"enabled":false},`, "", 1),
		"missing enabled":  strings.Replace(hostedFixture, `"mcp":{"enabled":false}`, `"mcp":{}`, 1),
		"null enabled":     strings.Replace(hostedFixture, `"mcp":{"enabled":false}`, `"mcp":{"enabled":null}`, 1),
		"string enabled":   strings.Replace(hostedFixture, `"mcp":{"enabled":false}`, `"mcp":{"enabled":"false"}`, 1),
		"nested duplicate": strings.Replace(hostedFixture, `"mcp":{"enabled":false}`, `"mcp":{"enabled":false,"enabled":true}`, 1),
		"top duplicate":    strings.Replace(hostedFixture, `"mcp":{"enabled":false}`, `"mcp":{"enabled":false},"mcp":{"enabled":true}`, 1),
		"nested array":     strings.Replace(hostedFixture, `"mcp":{"enabled":false}`, `"mcp":[]`, 1),
		"trailing value":   hostedFixture + `{}`,
		"array root":       `[]`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(body), f, "proj_example", []string{"private-value"}); err == nil {
				t.Fatal("invalid hosted settings accepted")
			}
		})
	}
}
func TestHostedToolInventoryAcceptsJSONWhitespace(t *testing.T) {
	body := strings.ReplaceAll(hostedFixture, `"enabled":`, `"enabled" : `)
	items, more, cursor, err := projectPage([]byte(body), hostedTestFamily(t), "proj_example", nil)
	if err != nil || more || cursor != "" || len(items) != 1 {
		t.Fatalf("valid whitespace rejected: items=%d more=%v cursor=%q err=%v", len(items), more, cursor, err)
	}
}
