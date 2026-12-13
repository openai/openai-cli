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

func TestInventoryHostedToolsAdminRoute(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/hosted_tool_permissions" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || len(r.URL.Query()) != 0 || r.ContentLength > 0 {
			t.Error("unexpected method, route, scope, query or body")
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
			t.Error("wrong credential class")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"file_search":{"enabled":true,"private":"synthetic-content-secret"},"web_search":{"enabled":false},"image_generation":{"enabled":true},"mcp":{"enabled":false},"code_interpreter":{"enabled":true},"future_tool":{"enabled":true,"secret":"synthetic-content-secret"}}`)

	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "hosted_tools"})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("request count=%d", calls.Load())
	}
	var result struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string           `json:"name"`
			Selected bool             `json:"selected"`
			Complete bool             `json:"complete"`
			Pages    int              `json:"pages"`
			Items    []map[string]any `json:"items"`
		} `json:"families"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !result.Complete {
		t.Fatalf("missing complete JSON report: %v", err)
	}
	want := []map[string]any{{
		"file_search":      map[string]any{"enabled": true},
		"web_search":       map[string]any{"enabled": false},
		"image_generation": map[string]any{"enabled": true},
		"mcp":              map[string]any{"enabled": false},
		"code_interpreter": map[string]any{"enabled": true},
	}}
	found := false
	for _, f := range result.Families {
		if f.Name == "hosted_tools" {
			found = f.Selected && f.Complete && f.Pages == 1 && reflect.DeepEqual(f.Items, want)
		}
	}
	if !found {
		t.Fatal("hosted tools projection missing or incorrect")
	}
	for _, value := range []string{"synthetic-content-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
		if strings.Contains(out.String(), value) {
			t.Fatal("secret reached output")
		}
	}
}
func TestInventoryHostedToolsNoAPIKeyFallback(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	t.Setenv("OPENAI_ADMIN_KEY", "")
	t.Setenv("OPENAI_API_KEY", "synthetic-api-credential")
	var leaked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), "synthetic-api-credential") {
			leaked.Store(true)
		}
		http.Error(w, "denied synthetic-content-secret", http.StatusUnauthorized)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "hosted_tools"})
	if err == nil {
		t.Fatal("missing Admin credential reported complete")
	}
	if leaked.Load() || strings.Contains(out.String(), "synthetic-api-credential") || strings.Contains(out.String(), "synthetic-content-secret") {
		t.Fatal("credential or error body reached route or output")
	}
	var result struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string           `json:"name"`
			Selected bool             `json:"selected"`
			Complete bool             `json:"complete"`
			Status   string           `json:"status"`
			Items    []map[string]any `json:"items"`
		} `json:"families"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Complete {
		t.Fatalf("missing incomplete report: %v", err)
	}
	found := false
	for _, f := range result.Families {
		if f.Name == "hosted_tools" {
			found = f.Selected && !f.Complete && f.Status != "not_selected" && len(f.Items) == 0
		}
	}
	if !found {
		t.Fatal("selected hosted tools family not reported incomplete")
	}
}
func TestInventoryHostedToolsAdminDenialRedacted(t *testing.T) {
	var out, diagnostic bytes.Buffer
	root := inventoryTestRoot(t, &out)
	root.ErrWriter = &diagnostic
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/organization/projects/proj_synthetic/hosted_tool_permissions" || r.Header.Get("OpenAI-Project") != "proj_synthetic" {
			t.Error("unexpected route or scope")
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
			t.Error("wrong credential class")
		}
		http.Error(w, "synthetic-denial-body-secret", http.StatusForbidden)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "hosted_tools"})
	if err == nil || calls.Load() != 1 {
		t.Fatalf("denial did not fail after one request: calls=%d err=%v", calls.Load(), err)
	}
	for _, secret := range []string{"synthetic-denial-body-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
		if strings.Contains(out.String(), secret) || strings.Contains(diagnostic.String(), secret) || strings.Contains(err.Error(), secret) {
			t.Fatal("sensitive fixture reached output or error")
		}
	}
	var result struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string           `json:"name"`
			Selected bool             `json:"selected"`
			Complete bool             `json:"complete"`
			Status   string           `json:"status"`
			Items    []map[string]any `json:"items"`
		} `json:"families"`
	}
	if e := json.Unmarshal(out.Bytes(), &result); e != nil || result.Complete {
		t.Fatalf("missing incomplete JSON report: %v", e)
	}
	found := false
	for _, f := range result.Families {
		if f.Name == "hosted_tools" {
			found = f.Selected && !f.Complete && f.Status == "permission_denied" && len(f.Items) == 0
		}
	}
	if !found {
		t.Fatal("denied hosted tools family not reported accurately")
	}
}
func TestInventoryHostedToolsTextSummary(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"file_search":{"enabled":true},"web_search":{"enabled":false},"image_generation":{"enabled":true},"mcp":{"enabled":false},"code_interpreter":{"enabled":true},"private":"synthetic-content-secret"}`)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "--format", "text", "inventory", "--project-id", "proj_synthetic", "--family", "hosted_tools"})
	if err != nil || calls.Load() != 1 {
		t.Fatalf("text summary failed: calls=%d err=%v", calls.Load(), err)
	}
	for _, want := range []string{"proj_synthetic  ·  1 of 1 check complete", "Hosted tools           3 of 5 enabled", "openai inventory export --project-id proj_synthetic --family hosted_tools"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("text summary missing %q", want)
		}
	}
	if strings.Contains(out.String(), "synthetic-content-secret") || strings.Contains(out.String(), "synthetic-admin-credential") {
		t.Fatal("sensitive fixture reached text summary")
	}
}
