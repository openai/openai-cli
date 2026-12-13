package inventory

import (
	"context"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func spendLimitTestFamily(t *testing.T) family {
	t.Helper()
	for _, f := range families {
		if f.name == "spend_limit" {
			return f
		}
	}
	t.Fatal("spend_limit family is not registered")
	return family{}
}

func TestSpendLimitInventoryProjection(t *testing.T) {
	spendLimitTestFamily(t)
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"spend_limit"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || !f.single || path != "organization/projects/proj_example/spend_limit" || len(q) != 0 {
			t.Fatalf("unexpected request: family=%s path=%s query=%v", f.name, path, q)
		}
		return []byte(`{"object":"project.spend_limit","threshold_amount":12345,"currency":"USD","interval":"month","enforcement":{"status":"enforcing","private":"private-value"},"private":"private-value"}`), 200, nil
	})
	if !strings.Contains(r.Redaction, "financial policy") || !strings.Contains(r.Redaction, "sensitive") {
		t.Fatal("report omits retained financial sensitivity")
	}
	if !r.Complete || calls != 1 {
		t.Fatalf("complete=%v calls=%d", r.Complete, calls)
	}
	var selected *familyResult
	for i := range r.Families {
		if r.Families[i].Name == "spend_limit" {
			selected = &r.Families[i]
		}
	}
	want := []map[string]any{{"object": "project.spend_limit", "threshold_amount": int64(12345), "currency": "USD", "interval": "month", "enforcement": map[string]any{"status": "enforcing"}}}
	if selected == nil || !selected.Selected || !selected.Complete || selected.Status != "complete" || selected.Pages != 1 || !reflect.DeepEqual(selected.Items, want) {
		t.Fatalf("unexpected spend limit result: %#v", selected)
	}
}

func TestSpendLimitInventoryValidation(t *testing.T) {
	f := spendLimitTestFamily(t)
	valid := []string{
		`{"object":"project.spend_limit","threshold_amount":0,"currency":"USD","interval":"month","enforcement":{"status":"inactive"}}`,
		`{"object":"project.spend_limit","threshold_amount":9223372036854775807,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
	}
	for _, body := range valid {
		items, more, cursor, err := projectPage([]byte(body), f, "proj_example", nil)
		if err != nil || more || cursor != "" || len(items) != 1 {
			t.Fatalf("valid page rejected: items=%v more=%v cursor=%q err=%v", items, more, cursor, err)
		}
	}
	invalid := map[string]string{
		"missing object":    `{"threshold_amount":1,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
		"wrong object":      `{"object":"organization.spend_limit","threshold_amount":1,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
		"missing amount":    `{"object":"project.spend_limit","currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
		"null amount":       `{"object":"project.spend_limit","threshold_amount":null,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
		"fractional amount": `{"object":"project.spend_limit","threshold_amount":1.5,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
		"overflow amount":   `{"object":"project.spend_limit","threshold_amount":9223372036854775808,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
		"unknown currency":  `{"object":"project.spend_limit","threshold_amount":1,"currency":"future","interval":"month","enforcement":{"status":"enforcing"}}`,
		"unknown interval":  `{"object":"project.spend_limit","threshold_amount":1,"currency":"USD","interval":"future","enforcement":{"status":"enforcing"}}`,
		"null enforcement":  `{"object":"project.spend_limit","threshold_amount":1,"currency":"USD","interval":"month","enforcement":null}`,
		"missing status":    `{"object":"project.spend_limit","threshold_amount":1,"currency":"USD","interval":"month","enforcement":{}}`,
		"unknown status":    `{"object":"project.spend_limit","threshold_amount":1,"currency":"USD","interval":"month","enforcement":{"status":"future"}}`,
		"duplicate status":  `{"object":"project.spend_limit","threshold_amount":1,"currency":"USD","interval":"month","enforcement":{"status":"inactive","status":"enforcing"}}`,
		"duplicate amount":  `{"object":"project.spend_limit","threshold_amount":1,"threshold_amount":2,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}`,
		"trailing value":    `{"object":"project.spend_limit","threshold_amount":1,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}} {}`,
	}
	for name, body := range invalid {
		t.Run(name, func(t *testing.T) {
			items, _, _, err := projectPage([]byte(body), f, "proj_example", nil)
			if err == nil || len(items) != 0 {
				t.Fatalf("invalid page accepted: items=%v err=%v", items, err)
			}
		})
	}
}
