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
		{"all empty", empty, empty, empty, "missing", "missing", 0},
		{"group assigned", empty, `{"data":[{"group_id":"group_example"}],"has_more":false}`, empty, "present", "missing", 0},
		{"user permission compensated by group", "forbidden", `{"data":[{"group_id":"group_example"}],"has_more":false}`, empty, "present", "missing", 0},
		{"incomplete", empty, "forbidden", `{"data":[],"has_more":true}`, "unknown", "unknown", 1},
		{"configured", `{"data":[{"id":"user_example"}],"has_more":true}`, empty, `{"data":[{"id":"alert_a"}],"has_more":false}`, "present", "present", 0},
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
		})
	}
}
