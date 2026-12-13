package inventory

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestHealthAlertRulesPaginationAndProjection(t *testing.T) {
	found := false
	for _, f := range families {
		if f.name == "health_alert_rules" {
			found = true
		}
	}
	if !found {
		t.Fatal("health alert rules family is not registered")
	}
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"health_alert_rules"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || path != "organization/projects/proj_example/health/alert_rules" || q.Get("limit") != "100" || q.Get("after") != "" {
			t.Fatalf("wrong request: family=%s path=%s query=%v", f.name, path, q)
		}
		switch calls {
		case 1:
			if q.Get("page") != "" {
				t.Fatal("unexpected first page")
			}
			return []byte(`{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a","enabled":true,"version":1,"created_at":10,"updated_at":20,"name":"private-value","condition":{"x":"private-value"},"notifications":{"email":"private-value"}}],"has_more":true,"next":"opaque+/="}`), 200, nil
		case 2:
			if q.Get("page") != "opaque+/=" {
				t.Fatalf("wrong continuation: %q", q.Get("page"))
			}
			return []byte(`{"object":"page","data":[],"has_more":true,"next":"second-page"}`), 200, nil
		case 3:
			if q.Get("page") != "second-page" {
				t.Fatalf("wrong continuation: %q", q.Get("page"))
			}
			return []byte(`{"object":"page","data":[{"object":"health.alert_rule","id":"rule_b","enabled":false,"version":2,"created_at":11,"updated_at":21}],"has_more":false,"next":null}`), 200, nil
		default:
			t.Fatal("unexpected extra request")
			return nil, 0, nil
		}
	})
	if !r.Complete || calls != 3 {
		t.Fatalf("incomplete result: complete=%v calls=%d", r.Complete, calls)
	}
	var selected *familyResult
	for i := range r.Families {
		if r.Families[i].Name == "health_alert_rules" {
			selected = &r.Families[i]
		}
	}
	if selected == nil || !selected.Complete || selected.Pages != 3 || len(selected.Items) != 2 {
		t.Fatalf("wrong family result: %#v", selected)
	}
	if selected.Items[0]["enabled"] != true || selected.Items[1]["enabled"] != false || len(selected.Items[0]) != 6 {
		t.Fatalf("wrong metadata projection: %#v", selected.Items)
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private-value") || strings.Contains(string(encoded), "opaque+/=") {
		t.Fatalf("private value or continuation leaked: %s", encoded)
	}
}

func TestHealthAlertRulePageValidation(t *testing.T) {
	var f family
	for _, candidate := range families {
		if candidate.name == "health_alert_rules" {
			f = candidate
		}
	}
	if f.name == "" {
		t.Fatal("health alert rules family is not registered")
	}
	cases := []struct{ name, body string }{
		{"wrong envelope", `{"object":"list","data":[],"has_more":false,"next":null}`},
		{"missing data", `{"object":"page","has_more":false,"next":null}`},
		{"missing next", `{"object":"page","data":[],"has_more":false}`},
		{"missing cursor", `{"object":"page","data":[],"has_more":true,"next":null}`},
		{"terminal cursor", `{"object":"page","data":[],"has_more":false,"next":"unexpected"}`},
		{"empty cursor", `{"object":"page","data":[],"has_more":true,"next":""}`},
		{"secret cursor", `{"object":"page","data":[],"has_more":true,"next":"prefix-private-value"}`},
		{"control cursor", `{"object":"page","data":[],"has_more":true,"next":"line\nbreak"}`},
		{"oversized cursor", `{"object":"page","data":[],"has_more":true,"next":"` + strings.Repeat("x", 8193) + `"}`},
		{"duplicate envelope", `{"object":"page","data":[],"has_more":false,"has_more":true,"next":null}`},
		{"wrong rule object", `{"object":"page","data":[{"object":"other","id":"rule_a"}],"has_more":false,"next":null}`},
		{"bad enabled", `{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a","enabled":"true"}],"has_more":false,"next":null}`},
		{"duplicate rule ID", `{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a"},{"object":"health.alert_rule","id":"rule_a"}],"has_more":false,"next":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(tc.body), f, "proj_example", []string{"private-value"}); err == nil {
				t.Fatal("invalid page accepted")
			}
		})
	}
	cursor := strings.Repeat("x", 8192)
	body := `{"object":"page","data":[],"has_more":true,"next":"` + cursor + `"}`
	items, more, got, err := projectPage([]byte(body), f, "proj_example", nil)
	if err != nil || !more || got != cursor || len(items) != 0 {
		t.Fatalf("valid empty continuation rejected: more=%v len=%d err=%v", more, len(items), err)
	}
}
func TestHealthAlertRulesPartialAndRepeatedCursor(t *testing.T) {
	cases := []struct {
		name, page2, want string
		status            int
	}{
		{"repeated cursor", `{"object":"page","data":[],"has_more":true,"next":"same"}`, "invalid_page", 200},
		{"later denial", `{"error":"private-value"}`, "permission_denied", 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"health_alert_rules"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
				calls++
				if calls == 1 {
					return []byte(`{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a","enabled":true,"name":"private-value"}],"has_more":true,"next":"same"}`), 200, nil
				}
				if calls != 2 || q.Get("page") != "same" || q.Get("after") != "" {
					t.Fatalf("unexpected continuation: %v", q)
				}
				return []byte(tc.page2), tc.status, nil
			})
			var selected *familyResult
			for i := range r.Families {
				if r.Families[i].Name == "health_alert_rules" {
					selected = &r.Families[i]
				}
			}
			if r.Complete || calls != 2 || selected == nil || selected.Complete || selected.Status != tc.want || selected.Pages != 1 || len(selected.Items) != 1 {
				t.Fatalf("wrong partial result: calls=%d family=%#v", calls, selected)
			}
			encoded, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "private-value") {
				t.Fatalf("private field or error leaked: %s", encoded)
			}
		})
	}
}
