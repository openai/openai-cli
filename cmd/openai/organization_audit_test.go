package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainOrganizationAuditReadsPagesAndReportsPartialCoverage(t *testing.T) {
	const secretMarker = "synthetic-never-print-this-secret"
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "Bearer synthetic-inventory-admin-key", r.Header.Get("Authorization"))
				assert.Equal(t, "org_audit", r.Header.Get("OpenAI-Organization"))
				assert.Equal(t, "literal", r.Header.Get("X-Audit-Test"))
				w.Header().Set("Content-Type", "application/json")
				after := r.URL.Query().Get("after")
				var page string
				switch r.URL.Path {
				case "/organization/projects":
					assert.Equal(t, "false", r.URL.Query().Get("include_archived"))
					switch after {
					case "":
						page = `{"data":[{"id":"proj_visible","name":"` + secretMarker + `"}],"has_more":true,"last_id":"projects/+"}`
					case "projects/+":
						page = `{"data":[{"id":"proj_forbidden"},{"id":"proj_stalled"}],"has_more":false}`
					}
				case "/organization/projects/proj_visible/api_keys":
					assert.Equal(t, "inactive", r.URL.Query().Get("owner_project_access"))
					switch after {
					case "":
						page = `{"data":[{"id":"key_first","owner_project_access":"inactive","value":"` + secretMarker + `"}],"has_more":true,"last_id":"keys/+"}`
					case "keys/+":
						page = `{"data":[{"id":"key-second","owner_project_access":"inactive","credential_status":"expired","future":{"token":"` + secretMarker + `"}}],"has_more":false}`
					}
				case "/organization/projects/proj_forbidden/api_keys":
					assert.Equal(t, "inactive", r.URL.Query().Get("owner_project_access"))
					w.WriteHeader(http.StatusForbidden)
					page = `{"error":{"message":"` + secretMarker + `"}}`
				case "/organization/projects/proj_stalled/api_keys":
					assert.Equal(t, "inactive", r.URL.Query().Get("owner_project_access"))
					if after == "" {
						page = `{"data":[{"id":"key_partial","owner_project_access":"inactive"}],"has_more":true,"last_id":"stalled"}`
					} else if after == "stalled" {
						page = `{"data":[],"has_more":true,"last_id":"stalled"}`
					}
				}
				if page == "" {
					t.Errorf("unexpected audit request: %s %s", r.URL.Path, r.URL.RawQuery)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, err := io.WriteString(w, page)
				assert.NoError(t, err)
			}))
			t.Cleanup(server.Close)
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "audit", "--format", format,
				"--organization", "org_audit", "--header", "X-Audit-Test: literal")
			require.Equal(t, 1, got.code, "%s", got.stderr)
			assert.Equal(t, int32(7), requests.Load())
			assert.NotContains(t, got.stdout+got.stderr, secretMarker)
			assert.Contains(t, got.stderr, "Organization audit incomplete")
			if format == "text" {
				assert.Contains(t, got.stdout, "Projects checked: 1 of 3 visible")
				assert.Contains(t, got.stdout, "Project proj_visible · key key_first")
				assert.Contains(t, got.stdout, "Project proj_visible · key key-second")
				assert.Contains(t, got.stdout, "Project proj_stalled · key key_partial")
				assert.Contains(t, got.stdout, "Project proj_forbidden · HTTP 403")
				assert.Contains(t, got.stdout, "Project proj_stalled · The list did not advance")
				return
			}
			assert.JSONEq(t, `{
				"check":"inactive_project_key_owner","scope":"visible_non_archived_projects",
				"project_list_checked":true,"projects_visible":3,"projects_checked":1,
				"findings":[{"project_id":"proj_visible","key_id":"key_first"},{"project_id":"proj_visible","key_id":"key-second"},
					{"project_id":"proj_stalled","key_id":"key_partial"}],
				"unknown":[{"stage":"project_api_keys","project_id":"proj_forbidden","reason":"access_denied","http_status":403},
					{"stage":"project_api_keys","project_id":"proj_stalled","reason":"pagination_stalled"}]
			}`, got.stdout)
		})
	}
}

func TestMainOrganizationAuditEmptyAndInvalidPages(t *testing.T) {
	for _, tc := range []struct {
		name, response, reason string
		status                 int
	}{
		{name: "empty", response: `{"data":[],"has_more":false}`},
		{name: "malformed record", response: `{"data":[{"id":"sk-synthetic-secret"}],"has_more":false}`, reason: "invalid_record"},
		{name: "missing continuation", response: `{"data":[],"has_more":true}`, reason: "pagination_stalled"},
		{name: "missing completion marker", response: `{"data":[]}`, reason: "invalid_page"},
		{name: "partial content", response: `{"data":[],"has_more":false}`, status: 206, reason: "request_failed"},
		{name: "redirect body", response: `{"data":[],"has_more":false}`, status: 302, reason: "request_failed"},
		{name: "usage page instead of project list", response: `{"object":"page","data":[],"has_more":false,"next_page":null}`, reason: "invalid_page"},
		{name: "error envelope", response: `{"object":"error","data":[],"has_more":false}`, reason: "invalid_page"},
		{name: "nonboolean marker", response: `{"data":[],"has_more":0}`, reason: "invalid_page"},
		{name: "short body", response: `{"data":[],"has_more":false}`, reason: "request_failed"},
		{name: "ambiguous list", response: `{"data":[],"d\u0061ta":[{"id":"proj_a"}],"has_more":false}`, reason: "invalid_page"},
		{name: "trailing response", response: `{"data":[],"has_more":false}{}`, reason: "invalid_page"},
		{name: "malformed suffix", response: `{"data":[],"has_more":false} sk-synthetic-secret`, reason: "invalid_page"},
		{name: "error with data", response: `{"error":{"message":"sk-synthetic-secret"},"data":[],"has_more":false}`, reason: "invalid_page"},
		{name: "authentication rejected", response: `{"error":{"message":"sk-synthetic-secret"}}`, status: 401, reason: "authentication_rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/organization/projects", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				if tc.name == "short body" {
					w.Header().Set("Content-Length", "29")
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, err := io.WriteString(w, tc.response)
				assert.NoError(t, err)
			}))
			t.Cleanup(server.Close)
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "audit", "--format", "json")
			assert.Equal(t, int32(1), requests.Load())
			assert.NotContains(t, got.stdout+got.stderr, "sk-synthetic-secret")
			var report struct {
				ProjectListChecked bool `json:"project_list_checked"`
				Findings           []any
				Unknown            []struct{ Stage, Reason string }
				ProjectsVisible    int `json:"projects_visible"`
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
			assert.Equal(t, 0, report.ProjectsVisible)
			assert.Empty(t, report.Findings)
			if tc.reason == "" {
				assert.Equal(t, 0, got.code)
				assert.Empty(t, got.stderr)
				assert.True(t, report.ProjectListChecked)
				assert.Empty(t, report.Unknown)
				return
			}
			assert.Equal(t, 1, got.code)
			assert.False(t, report.ProjectListChecked)
			require.Len(t, report.Unknown, 1)
			assert.Equal(t, "projects", report.Unknown[0].Stage)
			assert.Equal(t, tc.reason, report.Unknown[0].Reason)
		})
	}
}

func TestMainOrganizationAuditCompletesVisibleProjectsAfterListFailure(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodGet, r.Method)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/organization/projects":
			if r.URL.Query().Get("after") == "" {
				_, _ = io.WriteString(w, `{"data":[{"id":"proj_known"}],"has_more":true,"last_id":"continuation"}`)
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"message":"No more project visibility."}}`)
		case "/organization/projects/proj_known/api_keys":
			assert.Equal(t, "inactive", r.URL.Query().Get("owner_project_access"))
			_, _ = io.WriteString(w, `{"data":[{"id":"key_known","owner_project_access":"inactive"}],"has_more":false}`)
		default:
			t.Errorf("unexpected audit request: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "audit", "--format", "json", "--format-error", "json")
	require.Equal(t, 1, got.code)
	assert.Equal(t, int32(3), requests.Load())
	assert.JSONEq(t, `{
		"check":"inactive_project_key_owner","scope":"visible_non_archived_projects",
		"project_list_checked":false,"projects_visible":1,"projects_checked":1,
		"findings":[{"project_id":"proj_known","key_id":"key_known"}],
		"unknown":[{"stage":"projects","reason":"access_denied","http_status":403}]
	}`, got.stdout)
	assert.JSONEq(t, `{"message":"Organization audit incomplete. Review the checks marked unknown in the report."}`, got.stderr)
}

func TestMainOrganizationAuditProjectRecordsRequireSupportedObjectAndStatus(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodGet, r.Method)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/organization/projects" {
			_, _ = io.WriteString(w, `{"data":[
				{"id":"valid-active","object":"organization.project","status":"active"},
				{"id":"valid-omitted"},
				{"id":"valid-null-status","object":"organization.project","status":null},
				{"id":"invalid-object","object":"organization.group","status":"active"},
				{"id":"invalid-null-object","object":null},
				{"id":"invalid-status","object":"organization.project","status":"pending"},
				{"id":"invalid-status-type","status":0},
				{"id":"invalid-archived","status":"archived"}],"has_more":false}`)
			return
		}
		assert.Contains(t, []string{
			"/organization/projects/valid-active/api_keys",
			"/organization/projects/valid-omitted/api_keys",
			"/organization/projects/valid-null-status/api_keys",
		}, r.URL.Path)
		_, _ = io.WriteString(w, `{"data":[],"has_more":false}`)
	}))
	t.Cleanup(server.Close)
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "audit", "--format", "json")
	assert.Equal(t, 1, got.code)
	assert.Equal(t, int32(4), requests.Load())
	assert.JSONEq(t, `{
		"check":"inactive_project_key_owner","scope":"visible_non_archived_projects",
		"project_list_checked":false,"projects_visible":3,"projects_checked":3,
		"findings":[],"unknown":[{"stage":"projects","reason":"invalid_record"}]
	}`, got.stdout)
}

func TestMainOrganizationAuditHelpAndInvalidOutputAreOffline(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	env := keyInventoryEnv(server)
	help := runMainDispatchWithEnv(t, "bash", env, "openai", "admin", "audit", "--help")
	assert.Equal(t, 0, help.code)
	assert.Contains(t, help.stdout, "$ openai admin audit")
	assert.Empty(t, help.stderr)
	fullHelp := runMainDispatchWithEnv(t, "bash", env, "openai", "help", "--all", "admin", "audit")
	assert.Equal(t, 0, fullHelp.code)
	assert.Contains(t, fullHelp.stdout, "admin audit --format json")
	assert.Contains(t, fullHelp.stdout, "admin audit --empty-projects --organization-alerts")
	assert.Empty(t, fullHelp.stderr)
	invalid := runMainDispatchWithEnv(t, "bash", env, "openai", "admin", "audit", "--format", "jsonl")
	assert.Equal(t, 1, invalid.code)
	assert.Empty(t, invalid.stdout)
	assert.Contains(t, invalid.stderr, "Admin audit supports --format text or json")
	for _, target := range []string{"", "@unread-project-id.txt", "a/b", "synthetic-inventory-admin-key"} {
		invalid := runMainDispatchWithEnv(t, "bash", env, "openai", "admin", "audit", "--project-id", target)
		assert.Equal(t, 1, invalid.code)
		assert.Empty(t, invalid.stdout)
		assert.Contains(t, invalid.stderr, "--project-id requires a nonempty, literal project ID")
		assert.NotContains(t, invalid.stderr, "synthetic-inventory-admin-key")
	}
	assert.Zero(t, requests.Load())
}

func TestMainOrganizationAuditRequiresInactiveOwnerEvidence(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodGet, r.Method)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/organization/projects":
			_, _ = io.WriteString(w, `{"data":[{"id":"opaque-project"}],"has_more":false}`)
		case "/organization/projects/opaque-project/api_keys":
			assert.Equal(t, "inactive", r.URL.Query().Get("owner_project_access"))
			if r.URL.Query().Get("after") == "" {
				_, _ = io.WriteString(w, `{"has_more":true,"last_id":"opaque-cursor","data":[
					{"id":"key-active","owner_project_access":"active"},
					{"id":"key-wrong-object","object":"organization.user","owner_project_access":"inactive"},
					{"id":"key-conflict","owner_project_access":"inactive"},
					{"id":"key-missing"},
					{"id":"key-null","owner_project_access":null},
					{"id":"synthetic-inventory-admin-key","owner_project_access":"inactive"}]}`)
				return
			}
			assert.Equal(t, "opaque-cursor", r.URL.Query().Get("after"))
			_, _ = io.WriteString(w, `{"has_more":false,"data":[
				{"id":"key-conflict","owner_project_access":"active"},
				{"id":"tak-0123456789abcdef0123456789abcdef","owner_project_access":"inactive","credential_status":"expired"}]}`)
		default:
			t.Errorf("unexpected audit request: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "audit", "--format", "json")
	require.Equal(t, 1, got.code)
	assert.Equal(t, int32(3), requests.Load())
	assert.NotContains(t, got.stdout+got.stderr, "synthetic-inventory-admin-key")
	assert.JSONEq(t, `{
		"check":"inactive_project_key_owner","scope":"visible_non_archived_projects",
		"project_list_checked":true,"projects_visible":1,"projects_checked":0,
		"findings":[{"project_id":"opaque-project","key_id":"tak-0123456789abcdef0123456789abcdef"}],
		"unknown":[{"stage":"project_api_keys","project_id":"opaque-project","reason":"invalid_record"}]
	}`, got.stdout)
}

func TestMainOrganizationAuditExplicitProjectSkipsProjectList(t *testing.T) {
	for _, tc := range []struct {
		name string
		deny bool
	}{
		{name: "read"},
		{name: "denied", deny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/organization/projects/opaque-target/api_keys", r.URL.Path)
				assert.Equal(t, "inactive", r.URL.Query().Get("owner_project_access"))
				assert.False(t, r.URL.Query().Has("status"))
				w.Header().Set("Content-Type", "application/json")
				if tc.deny {
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, `{"error":{"message":"synthetic private permission detail"}}`)
					return
				}
				_, _ = io.WriteString(w, `{"data":[{"id":"key-target","owner_project_access":"inactive"}],"has_more":false}`)
			}))
			t.Cleanup(server.Close)
			env := keyInventoryEnv(server)
			got := runMainDispatchWithEnv(t, "bash", env, "openai", "admin", "audit", "--project-id", "opaque-target", "--format", "json")
			text := runMainDispatchWithEnv(t, "bash", env, "openai", "admin", "audit", "--project-id", "opaque-target")
			assert.Equal(t, int32(2), requests.Load())
			assert.Contains(t, text.stdout, "Selected project: opaque-target")
			assert.NotContains(t, text.stdout, "visible")
			if tc.deny {
				assert.Equal(t, 1, got.code)
				assert.Equal(t, 1, text.code)
				assert.Contains(t, text.stdout, "Project key check: unknown")
				assert.NotContains(t, got.stdout+got.stderr+text.stdout+text.stderr, "synthetic private permission detail")
				assert.JSONEq(t, `{
					"check":"inactive_project_key_owner","scope":"selected_project","project_id":"opaque-target","projects_checked":0,
					"findings":[],"unknown":[{"stage":"project_api_keys","project_id":"opaque-target","reason":"access_denied","http_status":403}]
				}`, got.stdout)
				return
			}
			assert.Zero(t, got.code)
			assert.Zero(t, text.code)
			assert.Contains(t, text.stdout, "Project key check: complete")
			assert.JSONEq(t, `{
				"check":"inactive_project_key_owner","scope":"selected_project","project_id":"opaque-target","projects_checked":1,
				"findings":[{"project_id":"opaque-target","key_id":"key-target"}],"unknown":[]
			}`, got.stdout)
		})
	}
}
