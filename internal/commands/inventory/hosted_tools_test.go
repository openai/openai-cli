package inventory

import (
	"strings"
	"testing"
)

const hostedFixture = `{"file_search":{"enabled":true,"private":"private-value"},"web_search":{"enabled":false},"image_generation":{"enabled":true},"mcp":{"enabled":false},"code_interpreter":{"enabled":true},"future_tool":{"enabled":true,"secret":"private-value"}}`

func TestHostedToolInventoryProjection(t *testing.T) {
	want := []map[string]any{{
		"file_search":      map[string]any{"enabled": true},
		"web_search":       map[string]any{"enabled": false},
		"image_generation": map[string]any{"enabled": true},
		"mcp":              map[string]any{"enabled": false},
		"code_interpreter": map[string]any{"enabled": true},
	}}
	checkSettingProjection(t, "hosted_tools", "hosted_tool_permissions", hostedFixture, want)
}

func TestHostedToolInventoryRejectsMalformedSettings(t *testing.T) {
	f := testFamily("hosted_tools")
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
	items, more, cursor, err := projectPage([]byte(body), testFamily("hosted_tools"), "proj_example", nil)
	if err != nil || more || cursor != "" || len(items) != 1 {
		t.Fatalf("valid whitespace rejected: items=%d more=%v cursor=%q err=%v", len(items), more, cursor, err)
	}
}
