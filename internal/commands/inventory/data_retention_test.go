package inventory

import (
	"fmt"
	"testing"
)

func TestDataRetentionInventoryProjection(t *testing.T) {
	want := []map[string]any{{"object": "project.data_retention", "type": "zero_data_retention"}}
	checkSettingProjection(t, "data_retention", "data_retention", `{"object":"project.data_retention","type":"zero_data_retention","private":"private-value"}`, want)
}

func TestDataRetentionInventoryValidation(t *testing.T) {
	f := testFamily("data_retention")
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
