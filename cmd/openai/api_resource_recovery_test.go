package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainAPIResourceRecovery(t *testing.T) {
	const hidden = "synthetic-private"
	const permission = "Permission checks: "
	const list = "List options: "
	invite := []string{"admin", "invites", "create", "--email", "user@example.invalid", "--role", "reader", "--project", `{"id":"synthetic-private","role":"member"}`}
	for _, tc := range []struct {
		name       string
		args       []string
		status     int
		code       string
		cause      string
		label      string
		topic      string
		helpMarker string
	}{
		{"permission without canonical prose", []string{"files", "list"}, 401, "insufficient_permissions", "permissions", permission, "help permissions", "CHECK THE REQUIRED PERMISSION"},
		{"missing scope", []string{"files", "list"}, 401, "missing_scope", "permissions", permission, "help permissions", "CHECK THE REQUIRED PERMISSION"},
		{"invite project input", invite, 403, "invalid_project_invite", "invite's --project entries", "Invite options: ", "help admin invites create", "--email"},
		{"forbidden connection project", []string{"models", "list"}, 403, "not_authorized_invalid_project", "cannot access the requested project", "Project settings: ", "--help --project", "OPENAI_PROJECT_ID"},
		{"unsupported region", []string{"models", "list"}, 403, "unsupported_country_region_territory", "country or region", "Endpoint settings: ", "--help --base-url", "OPENAI_BASE_URL"},
		{"missing file", []string{"files", "retrieve", hidden}, 404, "not_found", "retrieve the file", list, "help files list", "files list"},
		{"missing batch", []string{"batches", "retrieve", hidden}, 404, "not_found", "retrieve the batch", list, "help batches list", "batches list"},
		{"missing vector store", []string{"vector-stores", "retrieve", hidden}, 404, "not_found", "retrieve the vector store", list, "help vector-stores list", "vector-stores list"},
		{"missing admin project", []string{"admin", "projects", "retrieve", hidden}, 404, "project_not_found", "retrieve the project", list, "help admin projects list", "admin projects list"},
		{"colon project route", []string{"admin:organization:projects", "retrieve", hidden}, 404, "project_not_found", "retrieve the project", list, "help admin projects list", "admin projects list"},
		{"project shortcut", []string{"projects", "retrieve", hidden}, 404, "project_not_found", "retrieve the project", list, "help admin projects list", "admin projects list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			details := map[string]string{"type": "invalid_request_error", "code": tc.code, "message": hidden}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("x-request-id", "req_resource_recovery")
				w.Header().Set("x-should-retry", "false")
				w.WriteHeader(tc.status)
				if err := json.NewEncoder(w).Encode(map[string]any{"error": details}); err != nil {
					t.Errorf("write synthetic response: %v", err)
				}
			}))
			t.Cleanup(server.Close)
			env := []string{"OPENAI_API_KEY=synthetic-key", "OPENAI_ADMIN_KEY=synthetic-admin", "OPENAI_BASE_URL=" + server.URL}
			command := append([]string{"./openai"}, tc.args...)
			result := runMainDispatchWithEnv(t, "bash", env, command...)
			require.Equal(t, 1, result.code)
			require.Empty(t, result.stdout)
			require.Contains(t, result.stderr, tc.cause)
			require.Contains(t, result.stderr, fmt.Sprintf("HTTP %d:", tc.status))
			require.Contains(t, result.stderr, "Request ID: req_resource_recovery")
			require.NotContains(t, result.stderr, hidden)
			_, tail, found := strings.Cut(result.stderr, tc.label)
			require.True(t, found, result.stderr)
			printed, _, _ := strings.Cut(tail, "\n")
			require.Equal(t, "./openai "+tc.topic, printed)
			help := runMainDispatchWithEnv(t, "bash", nil, strings.Fields(printed)...)
			require.Zero(t, help.code)
			require.Empty(t, help.stderr)
			require.Contains(t, help.stdout, tc.helpMarker)

			structured := runMainDispatchWithEnv(t, "bash", env, append(command, "--format-error", "json")...)
			require.Equal(t, 1, structured.code)
			require.Empty(t, structured.stdout)
			var actual map[string]string
			require.NoError(t, json.Unmarshal([]byte(structured.stderr), &actual))
			require.Equal(t, details, actual)
		})
	}
}
