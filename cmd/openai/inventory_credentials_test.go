package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestInventorySingleCredentialIsolation(t *testing.T) {
	cases := []struct{ name, api, admin, path, key, goodFamily, badFamily string }{
		{"api_only", "synthetic-scope-api-key", "", "/files", "synthetic-scope-api-key", "files", "rate_limits"},
		{"admin_only", "", "synthetic-scope-admin-key", "/organization/projects/proj_scope/rate_limits", "synthetic-scope-admin-key", "rate_limits", "files"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			seen := make(map[string][]string)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen[r.URL.Path] = append(seen[r.URL.Path], r.Header.Get("Authorization"))
				mu.Unlock()
				if r.Method != http.MethodGet || r.Header.Get("OpenAI-Project") != "proj_scope" {
					t.Error("unexpected method or project header")
				}
				if r.URL.Path != tc.path || r.Header.Get("Authorization") != "Bearer "+tc.key {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
			}))
			defer server.Close()
			env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=" + tc.api, "OPENAI_ADMIN_KEY=" + tc.admin, "NO_COLOR=1", "FORCE_COLOR=0"}
			result := runMainDispatchWithEnv(t, "bash", env, "openai", "inventory", "export", "--project-id", "proj_scope", "--family", "files", "--family", "rate_limits")
			if result.code == 0 {
				t.Error("missing credential should make the report incomplete")
			}
			var report struct {
				Complete bool `json:"complete"`
			}
			decoder := json.NewDecoder(strings.NewReader(result.stdout))
			if err := decoder.Decode(&report); err != nil || report.Complete {
				t.Error("expected an incomplete JSON inventory report")
			}
			var extra any
			if err := decoder.Decode(&extra); err != io.EOF {
				t.Error("expected exactly one JSON report")
			}
			if strings.Contains(result.stdout+result.stderr, tc.key) {
				t.Error("credential appeared in process output")
			}
			badPath := "/files"
			if tc.badFamily == "rate_limits" {
				badPath = "/organization/projects/proj_scope/rate_limits"
			}
			mu.Lock()
			defer mu.Unlock()
			if got := seen[tc.path]; len(got) != 1 || got[0] != "Bearer "+tc.key {
				t.Errorf("%s did not receive its expected credential exactly once", tc.goodFamily)
			}
			if len(seen[badPath]) > 1 {
				t.Errorf("%s was retried", tc.badFamily)
			}
			for _, auth := range seen[badPath] {
				if auth != "" {
					t.Errorf("%s received an unexpected authorization header", tc.badFamily)
				}
			}
			for path := range seen {
				if path != tc.path && path != badPath {
					t.Error("unexpected inventory path")
				}
			}
		})
	}
}
