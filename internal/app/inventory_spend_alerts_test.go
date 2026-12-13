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

func TestInventoryProjectSpendAlertsAdminAndPartialFailure(t *testing.T) {
	for _, deny := range []bool{false, true} {
		name := "complete"
		if deny {
			name = "second_page_denied"
		}
		t.Run(name, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			root := inventoryTestRoot(t, &out)
			root.ErrWriter = &diagnostic
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/spend_alerts" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.ContentLength > 0 {
					t.Error("unexpected method, route, scope, or body")
				}
				if r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
					t.Error("wrong credential class")
				}
				if r.URL.Query().Get("limit") != "100" {
					t.Error("wrong limit")
				}
				if n == 1 {
					if r.URL.Query().Get("after") != "" {
						t.Error("unexpected initial cursor")
					}
					io.WriteString(w, `{"object":"list","data":[{"id":"alert_a","object":"project.spend_alert","threshold_amount":100,"currency":"USD","interval":"month","notification_channel":{"recipients":["synthetic-content-secret"],"subject_prefix":"synthetic-content-secret"}}],"has_more":true,"first_id":"alert_a","last_id":"alert_a"}`)
					return
				}
				if n != 2 || r.URL.Query().Get("after") != "alert_a" {
					t.Error("wrong continuation")
				}
				if deny {
					http.Error(w, "synthetic-denial-secret", http.StatusForbidden)
					return
				}
				io.WriteString(w, `{"object":"list","data":[{"id":"alert_b","object":"project.spend_alert","threshold_amount":200,"currency":"USD","interval":"month"}],"has_more":false,"first_id":"alert_b","last_id":"alert_b"}`)
			}))
			defer server.Close()
			err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "spend_alerts"})
			if (err != nil) != deny || calls.Load() != 2 {
				t.Fatalf("wrong outcome: calls=%d err=%v", calls.Load(), err)
			}
			var report struct {
				Complete bool `json:"complete"`
				Families []struct {
					Name       string           `json:"name"`
					Selected   bool             `json:"selected"`
					Complete   bool             `json:"complete"`
					Status     string           `json:"status"`
					HTTPStatus int              `json:"http_status"`
					Pages      int              `json:"pages"`
					Items      []map[string]any `json:"items"`
				} `json:"families"`
			}
			if e := json.Unmarshal(out.Bytes(), &report); e != nil || report.Complete == deny {
				t.Fatalf("wrong report: %v", e)
			}
			found := false
			for _, f := range report.Families {
				if f.Name != "spend_alerts" {
					continue
				}
				found = true
				if !f.Selected || f.Complete == deny {
					t.Fatalf("wrong family state: %#v", f)
				}
				if deny {
					if f.Status != "permission_denied" || f.HTTPStatus != 403 || f.Pages != 1 || len(f.Items) != 1 {
						t.Fatalf("partial result lost: %#v", f)
					}
				} else if f.Pages != 2 || len(f.Items) != 2 || f.Items[1]["threshold_amount"] != float64(200) {
					t.Fatalf("wrong complete result: %#v", f)
				}
				if len(f.Items) > 0 && (f.Items[0]["threshold_amount"] != float64(100) || f.Items[0]["currency"] != "USD" || f.Items[0]["interval"] != "month") {
					t.Fatalf("missing metadata: %#v", f.Items[0])
				}
				for _, item := range f.Items {
					if _, ok := item["notification_channel"]; ok {
						t.Fatal("notification channel exported")
					}
				}
			}
			if !found {
				t.Fatal("selected family missing")
			}
			errText := ""
			if err != nil {
				errText = err.Error()
			}
			for _, secret := range []string{"synthetic-content-secret", "synthetic-denial-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
				if strings.Contains(out.String(), secret) || strings.Contains(diagnostic.String(), secret) || strings.Contains(errText, secret) {
					t.Fatal("sensitive fixture reached output")
				}
			}
		})
	}
}

func TestInventoryProjectSpendAlertsDoesNotUseAPIKey(t *testing.T) {
	var out, diagnostic bytes.Buffer
	root := inventoryTestRoot(t, &out)
	root.ErrWriter = &diagnostic
	t.Setenv("OPENAI_ADMIN_KEY", "")
	t.Setenv("OPENAI_API_KEY", "synthetic-api-credential")
	var leaked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), "synthetic-api-credential") {
			leaked.Store(true)
		}
		http.Error(w, "synthetic-denial-secret", http.StatusUnauthorized)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "spend_alerts"})
	if err == nil || leaked.Load() {
		t.Fatal("API-only credential reached Admin route or succeeded")
	}
	if strings.Contains(out.String(), "synthetic-api-credential") || strings.Contains(diagnostic.String(), "synthetic-api-credential") || strings.Contains(err.Error(), "synthetic-api-credential") {
		t.Fatal("API credential reached output")
	}
	var report struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string `json:"name"`
			Selected bool   `json:"selected"`
			Complete bool   `json:"complete"`
		} `json:"families"`
	}
	if e := json.Unmarshal(out.Bytes(), &report); e != nil || report.Complete {
		t.Fatalf("missing incomplete report: %v", e)
	}
	found := false
	for _, f := range report.Families {
		if f.Name == "spend_alerts" && f.Selected && !f.Complete {
			found = true
		}
	}
	if !found {
		t.Fatal("selected incomplete family missing")
	}
}
