package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInventorySpendLimitRouteAndFailures(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		apiOnly bool
	}{
		{"policy", 200, `{"object":"project.spend_limit","threshold_amount":12345,"currency":"USD","interval":"month","enforcement":{"status":"enforcing","future":"synthetic-body-secret"},"future":"synthetic-body-secret"}`, false},
		{"not_found", 404, `{"error":"synthetic-body-secret"}`, false},
		{"forbidden", 403, `{"error":"synthetic-body-secret"}`, false},

		{"api_only", 401, `{"error":"synthetic-body-secret"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			root := inventoryTestRoot(t, &out)
			root.ErrWriter = &stderr
			if tc.apiOnly {
				t.Setenv("OPENAI_ADMIN_KEY", "")
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/spend_limit" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || len(r.URL.Query()) != 0 || r.ContentLength > 0 {
					t.Error("unexpected request shape")
				}
				auth := r.Header.Get("Authorization")
				if tc.apiOnly && strings.Contains(auth, "synthetic-api-credential") {
					t.Error("API credential reached Admin route")
				}
				if !tc.apiOnly && auth != "Bearer synthetic-admin-credential" {
					t.Error("wrong credential class")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "spend_limit"})
			if (err == nil) != (tc.status == 200) {
				t.Errorf("unexpected command result: %v", err)
			}
			if !tc.apiOnly && calls.Load() != 1 {
				t.Errorf("request count = %d", calls.Load())
			}
			if tc.apiOnly && calls.Load() > 1 {
				t.Errorf("unexpected retries: %d", calls.Load())
			}
			var report struct {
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
			if e := json.Unmarshal(out.Bytes(), &report); e != nil {
				t.Fatalf("invalid report: %v", e)
			}
			if !strings.Contains(out.String(), "financial policy") || !strings.Contains(out.String(), "sensitive") {
				t.Error("serialized report omits sensitivity notice")
			}
			if report.Complete != (tc.status == 200) {
				t.Error("incorrect overall completeness")
			}
			found := false
			for _, family := range report.Families {
				if family.Name != "spend_limit" {
					continue
				}
				found = true
				if !family.Selected || family.Complete != (tc.status == 200) {
					t.Error("incorrect family completeness")
				}
				if tc.status == 200 {
					want := []map[string]any{{"object": "project.spend_limit", "threshold_amount": float64(12345), "currency": "USD", "interval": "month", "enforcement": map[string]any{"status": "enforcing"}}}
					if family.Status != "complete" || !reflect.DeepEqual(family.Items, want) {
						t.Error("incorrect projection")
					}
				} else {
					if family.Complete || len(family.Items) != 0 {
						t.Error("failure became an empty success")
					}
					if tc.status == 403 && (family.HTTPStatus != 403 || family.Status != "permission_denied") {
						t.Error("403 was not reported as permission denied")
					}

					if tc.status == 404 && family.HTTPStatus != 404 {
						t.Error("404 status missing from report")
					}
					if tc.status == 404 && family.Status != "request_failed" {
						t.Error("404 was not reported as an incomplete read")
					}
				}
			}
			if !found {
				t.Error("selected family missing")
			}
			for _, secret := range []string{"synthetic-body-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
				if strings.Contains(out.String(), secret) || strings.Contains(stderr.String(), secret) || (err != nil && strings.Contains(err.Error(), secret)) {
					t.Error("sensitive fixture reached output")
				}
			}
		})
	}
}
