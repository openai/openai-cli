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

func TestInventoryProjectRolesAdminAndOpaqueCursor(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	const cursor = "https://example.invalid/?q=a&v=b"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/projects/proj_synthetic/roles" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.ContentLength > 0 {
			t.Error("unexpected method, route, scope, or body")
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
			t.Error("wrong credential class")
		}
		if r.URL.Query().Get("limit") != "100" {
			t.Error("wrong limit")
		}
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			if r.URL.Query().Get("after") != "" {
				t.Error("unexpected first cursor")
			}
			io.WriteString(w, `{"object":"list","data":[{"object":"role","id":"role_a","predefined_role":true,"name":"synthetic-content-secret","permissions":["synthetic-content-secret"]}],"has_more":true,"next":"https://example.invalid/?q=a&v=b"}`)
		case 2:
			if r.URL.Query().Get("after") != cursor {
				t.Error("cursor was not returned as a query value")
			}
			io.WriteString(w, `{"object":"list","data":[{"object":"role","id":"role_b","predefined_role":false}],"has_more":false,"next":null}`)
		default:
			t.Error("unexpected extra request")
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "roles"})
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
		if f.Name == "roles" && f.Complete {
			count = len(f.Items)
		}
	}
	if count != 2 {
		t.Fatalf("role count=%d", count)
	}
	for _, value := range []string{cursor, "synthetic-content-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
		if strings.Contains(out.String(), value) {
			t.Fatal("cursor or secret reached output")
		}
	}
}

func TestInventoryProjectRolesNoAPIKeyFallback(t *testing.T) {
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
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "roles"})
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
		if f.Name == "roles" {
			found = f.Selected && !f.Complete && f.Status != "not_selected"
		}
	}
	if !found {
		t.Fatal("selected roles not reported incomplete")
	}

}
