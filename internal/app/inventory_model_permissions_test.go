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

func TestInventoryModelPermissionsRouteAndFailures(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		apiOnly bool
	}{
		{"policy", 200, `{"object":"project.model_permissions","mode":"allow_list","model_ids":["gpt-4o"],"future":"synthetic-body-secret"}`, false},
		{"not_found", 404, `{"error":"synthetic-body-secret"}`, false},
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
				if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/model_permissions" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || len(r.URL.Query()) != 0 || r.ContentLength > 0 {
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
			err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "model_permissions"})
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
			if report.Complete != (tc.status == 200) {
				t.Error("incorrect overall completeness")
			}
			found := false
			for _, family := range report.Families {
				if family.Name != "model_permissions" {
					continue
				}
				found = true
				if !family.Selected || family.Complete != (tc.status == 200) {
					t.Error("incorrect family completeness")
				}
				if tc.status == 200 {
					want := []map[string]any{{"object": "project.model_permissions", "mode": "allow_list", "model_ids": []any{"gpt-4o"}}}
					if family.Status != "complete" || !reflect.DeepEqual(family.Items, want) {
						t.Error("incorrect projection")
					}
				} else {
					if family.Complete || len(family.Items) != 0 {
						t.Error("failure became an empty success")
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

func TestInventoryModelPermissionsIDLimit(t *testing.T) {
	var out, stderr bytes.Buffer
	root := inventoryTestRoot(t, &out)
	root.ErrWriter = &stderr
	var calls atomic.Int32
	body := `{"object":"project.model_permissions","mode":"allow_list","model_ids":[` + strings.Repeat(`"m",`, 100000) + `"synthetic-over-limit-secret"]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/model_permissions" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
			t.Error("unexpected scoped request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))

	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "model_permissions"})
	if err == nil {
		t.Fatal("over-limit policy reported success")
	}
	if calls.Load() != 1 {
		t.Errorf("request count = %d", calls.Load())
	}
	var report struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string            `json:"name"`
			Selected bool              `json:"selected"`
			Complete bool              `json:"complete"`
			Status   string            `json:"status"`
			Items    []json.RawMessage `json:"items"`
		} `json:"families"`
	}
	if e := json.Unmarshal(out.Bytes(), &report); e != nil {
		t.Fatalf("invalid report: %v", e)
	}
	if report.Complete {
		t.Error("over-limit report marked complete")
	}
	found := false
	for _, family := range report.Families {
		if family.Name != "model_permissions" {
			continue
		}
		found = true
		if !family.Selected || family.Complete || family.Status != "limit_reached" || len(family.Items) != 0 {
			t.Error("over-limit family was not withheld and marked incomplete")
		}
	}
	if !found {
		t.Error("selected family missing")
	}
	for _, secret := range []string{"synthetic-over-limit-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
		if strings.Contains(out.String(), secret) || strings.Contains(stderr.String(), secret) || strings.Contains(err.Error(), secret) {
			t.Error("sensitive fixture reached output")
		}
	}
}
