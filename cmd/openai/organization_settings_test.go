package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOrganizationSettingsCommands(t *testing.T) {
	cases := []struct {
		name string
		args []string
		path string
		body string
	}{
		{"profile retrieve", []string{"admin", "organization", "retrieve"}, "/v1/organization", ""},
		{"profile update clears description", []string{"admin", "organization", "update", "--description="}, "/v1/organization", `{"description":""}`},
		{"profile update title", []string{"admin", "organization", "update", "--title", "Example Organization"}, "/v1/organization", `{"title":"Example Organization"}`},
		{"tiers retrieve", []string{"admin", "organization", "service-tier-settings", "retrieve"}, "/v1/organization/service_tier_settings", ""},
		{"tiers allow all", []string{"admin", "organization", "service-tier-settings", "update", "--enabled-tiers", "all"}, "/v1/organization/service_tier_settings", `{"enabled_tiers":"all"}`},
		{"tiers allow selected", []string{"admin", "organization", "service-tier-settings", "update", "--enabled-tiers", "flex,fast"}, "/v1/organization/service_tier_settings", `{"enabled_tiers":["flex","fast"]}`},
		{"tiers Standard only", []string{"admin", "organization", "service-tier-settings", "update", "--enabled-tiers="}, "/v1/organization/service_tier_settings", `{"enabled_tiers":[]}`},
		{"keys retrieve", []string{"admin", "organization", "api-key-settings", "retrieve"}, "/v1/organization/api_key_settings", ""},
		{"keys update explicit false", []string{"admin:organization:api-key-settings", "update", "--service-account-keys-allowed=false"}, "/v1/organization/api_key_settings", `{"creation":{"service_account_keys":{"allowed":false}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				method := http.MethodGet
				if tc.body != "" {
					method = http.MethodPost
				}
				if r.Method != method || r.URL.Path != tc.path {
					t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, tc.path)
				}
				if got := r.Header.Values("Authorization"); !slices.Equal(got, []string{"Bearer synthetic-admin-key"}) {
					t.Error("request must use only the Admin API key")
				}
				if tc.body != "" {
					var got, want map[string]any
					if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
						t.Errorf("decode request: %v", err)
					}
					if err := json.Unmarshal([]byte(tc.body), &want); err != nil {
						t.Errorf("decode expected body: %v", err)
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("request body = %v, want %v", got, want)
					}
				} else if got, err := io.ReadAll(r.Body); err != nil || len(got) != 0 {
					t.Errorf("retrieve body = %q, read error = %v, want empty body", got, err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"organization","id":"org_synthetic"}`)
			}))
			defer server.Close()
			result := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1/",
				"OPENAI_ADMIN_KEY=synthetic-admin-key",
				"OPENAI_API_KEY=synthetic-project-key",
			}, append([]string{"openai", "--format", "json"}, tc.args...)...)
			if result.code != 0 || !strings.Contains(result.stdout, "org_synthetic") || requests.Load() != 1 {
				t.Fatalf("code = %d, requests = %d, stdout = %q, stderr = %q", result.code, requests.Load(), result.stdout, result.stderr)
			}
		})
	}
}

func TestOrganizationSettingsRejectsEmptyUpdates(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	for _, args := range [][]string{
		{"admin", "organization", "update"},
		{"admin", "organization", "update", "--title", "  "},
		{"admin", "organization", "service-tier-settings", "update", "--enabled-tiers", "all,fast"},
		{"admin", "organization", "api-key-settings", "update"},
	} {
		result := runMainDispatchWithEnv(t, "bash", []string{
			"OPENAI_BASE_URL=" + server.URL + "/v1/",
			"OPENAI_ADMIN_KEY=synthetic-admin-key",
		}, append([]string{"openai"}, args...)...)
		if result.code == 0 {
			t.Errorf("expected update error for %q", args)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("sent %d invalid updates", n)
	}
}

func TestOrganizationSettingsNeverFallsBackToProjectKey(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("project API key must not reach the organization settings endpoint")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	result := runMainDispatchWithEnv(t, "bash", []string{
		"OPENAI_BASE_URL=" + server.URL + "/v1/",
		"OPENAI_API_KEY=synthetic-project-key",
	}, "openai", "admin", "organization", "retrieve")
	if result.code == 0 || requests.Load() != 1 {
		t.Fatalf("code = %d, requests = %d, stderr = %q", result.code, requests.Load(), result.stderr)
	}
}

func TestOrganizationSettingsRejectsMalformedResponseBeforeFormatting(t *testing.T) {
	for _, body := range []string{`{"description":"synthetic description"} trailing`, "{\"description\":\"synthetic description\xff\"}"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(server.Close)
		for _, format := range []string{"raw", "json", "text"} {
			result := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_ADMIN_KEY=synthetic-admin-key",
			}, "openai", "--format", format, "admin", "organization", "retrieve")
			if result.code == 0 || result.stdout != "" || !strings.Contains(result.stderr, "invalid JSON") ||
				strings.Contains(result.stderr, "synthetic description") {
				t.Errorf("format %s: code=%d stdout=%q stderr=%q", format, result.code, result.stdout, result.stderr)
			}
		}
	}
}
