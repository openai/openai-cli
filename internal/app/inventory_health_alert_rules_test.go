package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInventoryHealthAlertRulesAdminAndOpaqueCursor(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	const cursor = "https://example.invalid/?q=a&v=b"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/health/alert_rules" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.ContentLength > 0 {
			t.Error("unexpected method, route, scope, or body")
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
			t.Error("wrong credential class")
		}
		if r.URL.Query().Get("limit") != "100" {
			t.Error("wrong limit")
		}
		w.Header().Set("Content-Type", "application/json")
		if _, ok := r.URL.Query()["after"]; ok {
			t.Error("unexpected after cursor")
		}
		switch n {
		case 1:
			if r.URL.Query().Get("page") != "" {
				t.Error("unexpected first cursor")
			}
			io.WriteString(w, `{"object":"page","data":[],"has_more":true,"next":"https://example.invalid/?q=a&v=b"}`)
		case 2:
			if r.URL.Query().Get("page") != cursor {
				t.Error("cursor was not returned as a query value")
			}
			io.WriteString(w, `{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a","organization_id":"org_synthetic","enabled":true,"version":1,"created_at":123,"updated_at":456,"name":"synthetic-content-secret","condition":{"secret":"synthetic-content-secret"},"notifications":["synthetic-content-secret"]}],"has_more":false,"next":null}`)
		default:
			t.Error("unexpected extra request")
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "health_alert_rules"})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("request count=%d", calls.Load())
	}
	var result struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string           `json:"name"`
			Complete bool             `json:"complete"`
			Items    []map[string]any `json:"items"`
		} `json:"families"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !result.Complete {
		t.Fatal("missing complete JSON report")
	}
	count := 0
	for _, f := range result.Families {
		if f.Name == "health_alert_rules" && f.Complete {
			count = len(f.Items)
			if len(f.Items) != 1 {
				t.Fatal("expected one projected alert rule")
			}
			item := f.Items[0]
			if item["id"] != "rule_a" || item["object"] != "health.alert_rule" || item["enabled"] != true || item["version"] != float64(1) || item["created_at"] != float64(123) || item["updated_at"] != float64(456) {
				t.Fatal("wrong projected alert metadata")
			}
			for _, key := range []string{"name", "condition", "notifications", "organization_id"} {
				if _, ok := item[key]; ok {
					t.Fatalf("unreviewed field %s retained", key)
				}
			}
		}
	}
	if count != 1 {
		t.Fatalf("alert rule count=%d", count)
	}
	for _, value := range []string{cursor, "synthetic-content-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
		if strings.Contains(out.String(), value) {
			t.Fatal("cursor or secret reached output")
		}
	}
}

func TestInventoryHealthAlertRulesNoAPIKeyFallback(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	t.Setenv("OPENAI_ADMIN_KEY", "")
	t.Setenv("OPENAI_API_KEY", "synthetic-api-credential")
	var leaked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), "synthetic-api-credential") {
			leaked.Store(true)
		}
		http.Error(w, "denied", http.StatusUnauthorized)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "health_alert_rules"})
	if err == nil {
		t.Fatal("missing Admin credential reported complete")
	}
	if leaked.Load() || strings.Contains(out.String(), "synthetic-api-credential") {
		t.Fatal("API credential reached Admin route or output")
	}
	var result struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string `json:"name"`
			Selected bool   `json:"selected"`
			Complete bool   `json:"complete"`
			Status   string `json:"status"`
		} `json:"families"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Complete {
		t.Fatalf("missing incomplete report: %v", err)
	}
	found := false
	for _, f := range result.Families {
		if f.Name == "health_alert_rules" {
			found = f.Selected && !f.Complete && f.Status != "not_selected"
		}
	}
	if !found {
		t.Fatal("selected alert rules not reported incomplete")
	}

}
func TestInventoryHealthAlertRulesAdminDenialRedacted(t *testing.T) {
	var out, diagnostic bytes.Buffer
	root := inventoryTestRoot(t, &out)
	root.ErrWriter = &diagnostic
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/health/alert_rules" || r.Header.Get("OpenAI-Project") != "proj_synthetic" {
			t.Error("unexpected route or scope")
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
			t.Error("wrong credential class")
		}
		if n == 1 {
			if r.URL.Query().Get("page") != "" {
				t.Error("unexpected first page cursor")
			}
			io.WriteString(w, `{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a","enabled":true}],"has_more":true,"next":"cursor_2"}`)
			return
		}
		if n != 2 || r.URL.Query().Get("page") != "cursor_2" {
			t.Error("unexpected continuation")
		}
		http.Error(w, "synthetic-denial-body-secret", http.StatusForbidden)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "health_alert_rules"})
	if err == nil || calls.Load() != 2 {
		t.Fatalf("denial did not fail after two requests: calls=%d err=%v", calls.Load(), err)
	}
	for _, secret := range []string{"synthetic-denial-body-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
		if strings.Contains(out.String(), secret) || strings.Contains(diagnostic.String(), secret) || strings.Contains(err.Error(), secret) {
			t.Fatal("sensitive fixture reached output or error")
		}
	}
	var result struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name       string           `json:"name"`
			Selected   bool             `json:"selected"`
			Complete   bool             `json:"complete"`
			Status     string           `json:"status"`
			HTTPStatus int              `json:"http_status"`
			Items      []map[string]any `json:"items"`
		} `json:"families"`
	}
	if e := json.Unmarshal(out.Bytes(), &result); e != nil || result.Complete {
		t.Fatalf("missing incomplete JSON report: %v", e)
	}
	found := false
	for _, f := range result.Families {
		if f.Name == "health_alert_rules" {
			found = f.Selected && !f.Complete && f.Status == "permission_denied" && f.HTTPStatus == 403 && len(f.Items) == 1 && f.Items[0]["id"] == "rule_a"
		}
	}
	if !found {
		t.Fatal("denied alert-rule family not reported accurately")
	}
}
