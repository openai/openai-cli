package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjectServiceTierCommands(t *testing.T) {
	for _, tc := range []struct{ name, command, body string }{
		{"retrieve", "admin projects service-tier-settings retrieve", ""},
		{"default only", "projects service-tier-settings update --default scale", `{"default":"scale"}`},
		{"all", "admin organization projects service-tier-settings update --enabled-tiers all", `{"enabled_tiers":"all"}`},
		{"standard only", "admin:organization:projects:service-tier-settings update --enabled-tiers=", `{"enabled_tiers":[]}`},
		{"empty array", "projects service-tier-settings update --enabled-tiers []", `{"enabled_tiers":[]}`},
		{"array", `admin projects service-tier-settings update --enabled-tiers ["flex","fast"]`, `{"enabled_tiers":["flex","fast"]}`},
		{"atomic", "admin projects service-tier-settings update --default fast --enabled-tiers flex,fast --enabled-tiers ultrafast", `{"default":"fast","enabled_tiers":["flex","fast","ultrafast"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := map[string]any{"object": "project.service_tier_settings", "default": "standard", "enabled_tiers": []string{"fast"}, "future": true}
			if tc.body != "" {
				require.NoError(t, json.Unmarshal([]byte(tc.body), &settings))
			}
			response, err := json.Marshal(settings)
			require.NoError(t, err)
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				assert.Equal(t, "/v1/organization/projects/proj_target/service_tier_settings", r.URL.RequestURI())
				assert.Equal(t, "proj_context", r.Header.Get("OpenAI-Project"))
				if r.Header.Get("Authorization") != "Bearer synthetic-admin" {
					t.Error("expected Admin authentication")
				}
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				if tc.body == "" {
					assert.Equal(t, http.MethodGet, r.Method)
					assert.Empty(t, body)
				} else {
					assert.Equal(t, http.MethodPost, r.Method)
					assert.JSONEq(t, tc.body, string(body))
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(response)
			}))
			defer server.Close()
			args := strings.Fields("openai --project proj_context " + tc.command + " --project-id proj_target --format json")
			got := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_ADMIN_KEY=synthetic-admin", "OPENAI_API_KEY=synthetic-project",
			}, args...)
			require.Zero(t, got.code, got.stderr)
			require.EqualValues(t, 1, count.Load())
			require.JSONEq(t, string(response), got.stdout)
		})
	}
}

func TestProjectServiceTierInvalidInputsStayOffline(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	for _, args := range []string{
		"retrieve", "retrieve --project-id ..", "retrieve --project-id proj_a extra",
		"update --project-id proj_a", "update --project-id proj_a --default flex",
		"update --project-id proj_a --default fast --enabled-tiers flex",
		"update --project-id proj_a --enabled-tiers all,fast",
		"update --project-id proj_a --enabled-tiers standard",
		"update --project-id proj_a --enabled-tiers null",
		"update --project-id proj_a --enabled-tiers [null]",
		`update --project-id proj_a --enabled-tiers ["all"]`,
		`update --project-id proj_a --enabled-tiers ["flex",]`,
		"update --project-id proj_a --enabled-tiers [] --enabled-tiers fast",
		"update --project-id proj_a --enabled-tiers fast,",
		"update --project-id proj_a --enabled-tiers [] --default fast",
		"update --project-id proj_a --default standard --project-id proj_b",
	} {
		got := runMainDispatchWithEnv(t, "bash", []string{
			"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_ADMIN_KEY=synthetic-admin",
		}, strings.Fields("openai projects service-tier-settings "+args)...)
		require.NotZero(t, got.code, args)
		require.Empty(t, got.stdout, args)
		require.Zero(t, count.Load(), args)
	}
}

func TestProjectServiceTierNotFound(t *testing.T) {
	const detail = `{"message":"No project found","code":"object_not_found","param":"project_id"}`
	for _, tc := range []struct{ name, args, want string }{
		{"read", "projects service-tier-settings retrieve", "could not retrieve"},
		{"write", "admin projects service-tier-settings update --default standard", "did not confirm"},
		{"structured", "projects service-tier-settings update --default fast --format-error json", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				assert.Equal(t, "/v1/organization/projects/proj_example/service_tier_settings", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Request-ID", "req_tiers")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":`+detail+`}`)
			}))
			defer server.Close()
			args := strings.Fields("openai " + tc.args + " --project-id proj_example")
			got := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_ADMIN_KEY=synthetic-admin",
			}, args...)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.EqualValues(t, 1, count.Load())
			if tc.want == "" {
				require.JSONEq(t, detail, got.stderr)
				return
			}
			require.Contains(t, got.stderr, tc.want)
			require.Contains(t, got.stderr, "help admin projects retrieve")
			require.Contains(t, got.stderr, "HTTP 404")
			require.Contains(t, got.stderr, "req_tiers")
			require.NotContains(t, got.stderr, "model ID")
			require.NotContains(t, got.stderr, "synthetic-admin")
		})
	}
}

func TestProjectServiceTierUncertainWrite(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"message":"temporarily unavailable"}}`)
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "bash", []string{
		"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_ADMIN_KEY=synthetic-admin",
	}, "openai", "admin", "projects", "service-tier-settings", "update", "--project-id", "proj_example", "--default", "standard", "--format-error", "json")
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "temporarily unavailable")
	require.EqualValues(t, 1, count.Load())
}

func TestProjectServiceTierResponseContract(t *testing.T) {
	const settings = `{"default":"standard","enabled_tiers":[]}`
	for _, tc := range []struct {
		name, action string
		status       int
		body, want   string
	}{
		{"future tier", "retrieve", 200, `{"default":"future","enabled_tiers":["future"],"extra":true}`, ""},
		{"inspect conflicting settings", "retrieve", 200, `{"default":"fast","enabled_tiers":[]}`, ""},
		{"all tiers", "update", 200, `{"default":"standard","enabled_tiers":"all"}`, ""},
		{"no optional tiers", "update", 200, settings, ""},
		{"reordered tiers", "update --enabled-tiers flex,fast", 200, `{"default":"standard","enabled_tiers":["fast","flex"],"project_id":"proj_example","extra":true}`, ""},
		{"different project", "retrieve", 200, `{"default":"standard","enabled_tiers":[],"project_id":"proj_other"}`, "conflicts"},
		{"different default", "update", 200, `{"default":"scale","enabled_tiers":[]}`, "conflicts"},
		{"fast stays disabled", "update --default fast", 200, `{"default":"fast","enabled_tiers":[]}`, "conflicts"},
		{"fast stays default", "update --enabled-tiers []", 200, `{"enabled_tiers":[],"default":"fast"}`, "conflicts"},
		{"all permits fast", "update --default fast", 200, `{"default":"fast","enabled_tiers":"all"}`, ""},
		{"missing tier", "update --enabled-tiers flex,fast", 200, `{"default":"standard","enabled_tiers":["fast"]}`, "conflicts"},
		{"additional tier", "update --enabled-tiers []", 200, `{"default":"standard","enabled_tiers":["fast"]}`, "conflicts"},
		{"all differs from list", "update --enabled-tiers all", 200, `{"default":"standard","enabled_tiers":["fast","flex","ultrafast"]}`, "conflicts"},
		{"list differs from all", "update --enabled-tiers flex", 200, `{"default":"standard","enabled_tiers":"all"}`, "conflicts"},
		{"redirect", "retrieve", 307, settings, "307"},
		{"partial read", "retrieve", 206, settings, "206"},
		{"accepted write", "update", 202, settings, "202"},
		{"partial write", "update", 206, settings, "206"},
		{"missing default", "retrieve", 200, `{"enabled_tiers":[]}`, "complete"},
		{"missing tiers", "update", 200, `{"default":"standard"}`, "complete"},
		{"invalid tier", "update", 200, `{"default":"standard","enabled_tiers":[null]}`, "complete"},
		{"duplicate field", "update", 200, `{"default":"fast","default":"standard","enabled_tiers":[]}`, "complete"},
		{"wrong resource", "retrieve", 200, `{"object":"other","default":"standard","enabled_tiers":[]}`, "complete"},
		{"error", "update", 200, `{"default":"standard","enabled_tiers":[],"error":{"message":"failed"}}`, "complete"},
		{"invalid JSON", "update", 200, `{"default":`, "invalid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/other-project" {
					t.Error("forwarded request to a different project")
				} else {
					if tc.status == http.StatusTemporaryRedirect {
						w.Header().Set("Location", "/other-project")
					}
					w.WriteHeader(tc.status)
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			args := strings.Fields("openai projects service-tier-settings " + tc.action + " --project-id proj_example --format json")
			if tc.action == "update" {
				args = append(args, "--default", "standard")
			}
			got := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_ADMIN_KEY=synthetic-admin",
			}, args...)
			require.EqualValues(t, 1, count.Load())
			if tc.want == "" {
				require.Zero(t, got.code, got.stderr)
				require.JSONEq(t, tc.body, got.stdout)
				return
			}
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, tc.want)
			if tc.action != "retrieve" {
				require.Contains(t, got.stderr, "Retrieve the project settings before retrying")
			}
		})
	}
}

func TestProjectServiceTierReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name, adminKey, message string
		status                  int
	}{
		{"project key only", "", "Admin", http.StatusUnauthorized},
		{"invalid response", "synthetic-admin", "invalid JSON", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.Header.Get("Authorization"), "synthetic-project") {
					t.Error("sent a project credential to an Admin endpoint")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				if tc.status == http.StatusOK {
					_, _ = io.WriteString(w, `{"default":`)
				} else {
					_, _ = io.WriteString(w, `{"error":{"message":"Admin key required"}}`)
				}
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_ADMIN_KEY=" + tc.adminKey, "OPENAI_API_KEY=synthetic-project",
			}, "openai", "projects", "service-tier-settings", "retrieve", "--project-id", "proj_example", "--format", "json")
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, tc.message)
		})
	}
}
