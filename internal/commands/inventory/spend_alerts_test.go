package inventory

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func spendAlertFamily(t *testing.T) family {
	t.Helper()
	for _, f := range families {
		if f.name == "spend_alerts" {
			return f
		}
	}
	t.Fatal("spend alerts family is not registered")
	return family{}
}

func TestProjectSpendAlertProjection(t *testing.T) {
	f := spendAlertFamily(t)
	page := `{"object":"list","data":[{"id":"alert_a","object":"project.spend_alert","threshold_amount":9223372036854775807,"currency":"USD","interval":"month","notification_channel":{"recipients":["private-value"],"subject_prefix":"private-value"},"unknown":"private-value"}],"has_more":false,"first_id":"alert_a","last_id":"alert_a"}`
	items, more, cursor, err := projectPage([]byte(page), f, "proj_example", []string{"private-value"})
	if err != nil || more || cursor != "alert_a" || len(items) != 1 {
		t.Fatalf("unexpected page: %#v %v %q %v", items, more, cursor, err)
	}
	item := items[0]
	if item["id"] != "alert_a" || item["object"] != "project.spend_alert" || item["threshold_amount"] != int64(9223372036854775807) || item["currency"] != "USD" || item["interval"] != "month" {
		t.Fatalf("unexpected projection: %#v", item)
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private-value") || strings.Contains(string(encoded), "notification_channel") || strings.Contains(string(encoded), "unknown") {
		t.Fatalf("unreviewed field leaked: %s", encoded)
	}
}

func TestProjectSpendAlertsPagination(t *testing.T) {
	spendAlertFamily(t)
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"spend_alerts"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || path != "organization/projects/proj_example/spend_alerts" || q.Get("limit") != "100" {
			t.Fatalf("wrong request: %s %#v", path, q)
		}
		switch calls {
		case 1:
			if q.Get("after") != "" {
				t.Fatal("unexpected initial cursor")
			}
			return []byte(`{"object":"list","data":[{"id":"alert_a","object":"project.spend_alert","threshold_amount":100,"currency":"USD","interval":"month","notification_channel":{"subject_prefix":"private-value"}}],"has_more":true,"first_id":"alert_a","last_id":"alert_a"}`), 200, nil
		case 2:
			if q.Get("after") != "alert_a" {
				t.Fatalf("wrong cursor: %q", q.Get("after"))
			}
			return []byte(`{"object":"list","data":[{"id":"alert_b","object":"project.spend_alert","threshold_amount":200,"currency":"USD","interval":"month"}],"has_more":false,"first_id":"alert_b","last_id":"alert_b"}`), 200, nil
		default:
			t.Fatal("unexpected request")
			return nil, 0, nil
		}
	})
	if !r.Complete || calls != 2 {
		t.Fatalf("incomplete result: %v, calls=%d", r.Complete, calls)
	}
	for _, result := range r.Families {
		if result.Name == "spend_alerts" {
			if !result.Complete || result.Pages != 2 || len(result.Items) != 2 || result.Items[1]["threshold_amount"] != int64(200) {
				t.Fatalf("unexpected family: %#v", result)
			}
			return
		}
	}
	t.Fatal("selected family missing")
}

func TestProjectSpendAlertValidation(t *testing.T) {
	f := spendAlertFamily(t)
	valid := `{"id":"alert_a","object":"project.spend_alert","threshold_amount":100,"currency":"USD","interval":"month"}`
	cases := []struct{ name, record string }{
		{"missing amount", strings.Replace(valid, `"threshold_amount":100,`, "", 1)},
		{"null amount", strings.Replace(valid, `"threshold_amount":100`, `"threshold_amount":null`, 1)},
		{"string amount", strings.Replace(valid, `"threshold_amount":100`, `"threshold_amount":"100"`, 1)},
		{"fractional amount", strings.Replace(valid, `"threshold_amount":100`, `"threshold_amount":1.5`, 1)},
		{"overflow amount", strings.Replace(valid, `"threshold_amount":100`, `"threshold_amount":9223372036854775808`, 1)},
		{"duplicate amount", strings.Replace(valid, `"threshold_amount":100`, `"threshold_amount":100,"threshold_amount":200`, 1)},
		{"missing currency", strings.Replace(valid, `"currency":"USD",`, "", 1)},
		{"unknown currency", strings.Replace(valid, `"currency":"USD"`, `"currency":"EUR"`, 1)},
		{"null interval", strings.Replace(valid, `"interval":"month"`, `"interval":null`, 1)},
		{"unknown interval", strings.Replace(valid, `"interval":"month"`, `"interval":"year"`, 1)},
		{"wrong object", strings.Replace(valid, `"project.spend_alert"`, `"other"`, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"object":"list","data":[` + tc.record + `],"has_more":false,"first_id":"alert_a","last_id":"alert_a"}`
			if _, _, _, err := projectPage([]byte(body), f, "proj_example", nil); err == nil {
				t.Fatal("invalid page accepted")
			}
		})
	}
	negative := strings.Replace(valid, `"threshold_amount":100`, `"threshold_amount":-1`, 1)
	body := `{"object":"list","data":[` + negative + `],"has_more":false,"first_id":"alert_a","last_id":"alert_a"}`
	items, _, _, err := projectPage([]byte(body), f, "proj_example", nil)
	if err != nil || len(items) != 1 || items[0]["threshold_amount"] != int64(-1) {
		t.Fatalf("schema-compatible integer rejected: %#v %v", items, err)
	}
}
