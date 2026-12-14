package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainOrganizationHealth(t *testing.T) {
	const empty = `{"data":[],"has_more":false}`
	for _, tc := range []struct {
		name, users, groups, alerts, accessStatus, alertStatus string
		status                                                 int
	}{
		{"wrong group project and alert type", empty, `{"data":[{"group_id":"group_example","project_id":"proj_other","object":"project.group"}],"has_more":false}`, `{"data":[{"id":"foo","object":"project.group"}],"has_more":false}`, "unknown", "unknown", 1},
		{"all empty", empty, empty, empty, "missing", "missing", 0},
		{"unfinished groups", empty, `{"data":[],"has_more":false,"next":"more"}`, empty, "unknown", "missing", 1},
		{"credential returned as resource ID", `{"data":[{"id":"synthetic-inventory-admin-key","object":"organization.project.user"}],"has_more":false}`, empty, `{"data":[{"id":"synthetic-inventory-admin-key","object":"project.spend_alert"}],"has_more":false}`, "unknown", "unknown", 1},
		{"group assigned", empty, `{"data":[{"group_id":"group_example","project_id":"proj_example","object":"project.group"}],"has_more":false}`, empty, "present", "missing", 0},
		{"user permission compensated by group", "forbidden", `{"data":[{"group_id":"group_example","project_id":"proj_example","object":"project.group"}],"has_more":false}`, empty, "present", "missing", 0},
		{"incomplete", empty, "forbidden", `{"data":[],"has_more":true}`, "unknown", "unknown", 1},
		{"configured", `{"data":[{"id":"user_example","object":"organization.project.user"}],"has_more":true}`, empty, `{"data":[{"id":"alert_a","object":"project.spend_alert"}],"has_more":false}`, "present", "present", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "GET", r.Method)
				w.Header().Set("Content-Type", "application/json")
				endpoint := strings.TrimPrefix(r.URL.Path, "/organization/projects/proj_example/")
				body := empty
				switch endpoint {
				case "users":
					body = tc.users
				case "groups":
					body = tc.groups
				case "service_accounts", "api_keys":
				case "spend_alerts":
					body = tc.alerts
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
				}
				if endpoint != "api_keys" {
					assert.Equal(t, "1", r.URL.Query().Get("limit"))
				}
				if body == "forbidden" {
					w.WriteHeader(403)
					body = `{"error":{"message":"private-marker"}}`
				}
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "audit", "--project-id", "proj_example", "--health", "--format", "json")
			require.Equal(t, tc.status, got.code, got.stderr)
			assert.Contains(t, got.stdout, `"check":"project_access_assignments","status":"`+tc.accessStatus+`"`)
			assert.Contains(t, got.stdout, `"check":"project_spend_alerts","status":"`+tc.alertStatus+`"`)
			assert.NotContains(t, got.stdout+got.stderr, "private-marker")
			assert.NotContains(t, got.stdout+got.stderr, "synthetic-inventory-admin-key")
		})
	}
}

func TestMainOrganizationHealthPolicy(t *testing.T) {
	const userList = `{"data":[{"id":"user_allowed","object":"organization.project.user","role":"owner"},{"id":"user_unexpected","object":"organization.project.user","role":"owner"},{"id":"user_member","object":"organization.project.user","role":"member"}],"has_more":false}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "org_fixture", r.Header.Get("OpenAI-Organization"))
		w.Header().Set("Content-Type", "application/json")
		result := `{"data":[],"has_more":false}`
		switch strings.TrimPrefix(r.URL.Path, "/organization/projects/proj_example/") {
		case "users":
			result = userList
		case "spend_alerts":
		case "api_keys":
			if r.URL.Query().Get("owner_project_access") == "any" {
				result = `{"data":[` + cleanupFixture("key_old", "200") + "," + cleanupFixture("key_opaque", "null") + `],"has_more":false}`
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, result)
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "audit", "--project-id", "proj_example", "--unused-before", "2020-01-01", "--allowed-owner", "user_allowed", "--organization", "org_fixture", "--format", "json")
	require.Equal(t, 0, got.code, got.stderr)
	assert.Contains(t, got.stdout, `"organization_context":"explicit"`)
	assert.Contains(t, got.stdout, `"unexpected_owners":[{"project_id":"proj_example","user_id":"user_unexpected"}]`)
	assert.Contains(t, got.stdout, `"key_id":"key_old","last_used_at":200,"status":"candidate"`)
	assert.Contains(t, got.stdout, `"key_id":"key_opaque","status":"unknown"`)
}
