package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainProjectAccessExplain(t *testing.T) {
	const projectList = `{"data":[` + setupProject + `],"has_more":false}`
	const groupRole = `{"resource_type":"api.project","id":"role_viewer","name":"Viewer","permissions":["models.read"],"assignment_sources":[{"principal_type":"group","principal_id":"group_eng"}]}`
	const userRole = `{"resource_type":"api.project","id":"role_editor","name":"Editor","permissions":["files.write"],"assignment_sources":[{"principal_type":"user","principal_id":"user_one"}]}`
	for _, tc := range []struct{ root, flag, id, res string }{{"org", "--user-id", "user_one", "users"}, {"admin", "--group-id", "group_eng", "groups"}} {
		t.Run(tc.root, func(t *testing.T) {
			principal := tc.res + "/" + tc.id
			secondRole := userRole
			if tc.flag == "--group-id" {
				secondRole = `{"resource_type":"api.project","id":"role_editor","name":"Editor","permissions":["files.write"],"assignment_sources":[{"principal_type":"tenant_group","principal_id":"group_parent"}]}`
			}
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, "GET", r.Method)
				assert.Equal(t, "Bearer "+setupAdminKey, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/organization/projects":
					_, _ = w.Write([]byte(projectList))
				case "/organization/" + principal + "/roles":
					_, _ = w.Write([]byte(`{"data":[` + strings.ReplaceAll(groupRole, "api.project", "api.organization") + `],"has_more":false}`))
				case "/projects/proj_created/" + principal + "/roles":
					switch r.URL.Query().Get("after") {
					case "":
						_, _ = w.Write([]byte(`{"data":[` + groupRole + `],"has_more":true,"next":"page_two"}`))
					case "page_two":
						_, _ = w.Write([]byte(`{"data":[` + secondRole + `],"has_more":false}`))
					default:
						t.Errorf("unexpected cursor")
					}
				default:
					t.Errorf("unexpected request %s", r.URL)
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + srv.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}, "openai", tc.root, "access", "explain", "--project", "Demo", tc.flag, tc.id, "--format", "json")
			require.Zero(t, got.code, "%+v", got)
			require.EqualValues(t, 4, calls.Load())
			var receipt struct {
				Project string `json:"project_id"`
				Scopes  []struct {
					Status string
					Roles  []json.RawMessage
				}
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
			require.Equal(t, "proj_created", receipt.Project)
			require.Len(t, receipt.Scopes, 2)
			require.Equal(t, "complete", receipt.Scopes[1].Status)
			require.Len(t, receipt.Scopes[1].Roles, 2)
			require.JSONEq(t, secondRole, string(receipt.Scopes[1].Roles[0]))
			require.JSONEq(t, groupRole, string(receipt.Scopes[1].Roles[1]))
		})
	}
}

func TestMainProjectAccessExplainUnknownAndUnavailableScopes(t *testing.T) {
	steps := []projectSetupStep{
		{"GET", "/organization/projects", "", 200, `{"data":[` + setupProject + `],"has_more":false}`},
		{"GET", "/organization/users/user_one/roles", "", 403, `{"error":{"message":"private response text"}}`},
		{"GET", "/projects/proj_created/users/user_one/roles", "", 200, `{"data":[{"resource_type":"api.project","id":"role_viewer","name":"Viewer","permissions":["read"],"assignment_sources":[]}],"has_more":false}`},
	}
	srv := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
	got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + srv.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}, "openai", "org", "access", "explain", "--project", "proj_created", "--user-id", "user_one", "--format", "json")
	require.NotZero(t, got.code)
	require.Contains(t, got.stdout, "HTTP 403")
	require.Contains(t, got.stdout, "unknown permissions or assignment sources")
	require.Contains(t, got.stdout, "role_viewer")
	require.NotContains(t, got.stdout+got.stderr, "private response text")
}

func TestMainProjectAccessExplainInvalidArgumentsAreOffline(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}
	for _, args := range [][]string{{"--user-id", "user", "--group-id", "group"}, {"--user-id", "../u"}, {}, {"--user-id", "user", "extra"}} {
		got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "admin", "access", "explain", "--project", "Demo"}, args...)...)
		require.Equal(t, 3, got.code, "%+v", got)
	}
}

func TestMainProjectAccessExplainSkipsAmbiguousOrOutOfScopeRoles(t *testing.T) {
	const first = `{"resource_type":"api.project","id":"role_one","name":"Reader","permissions":["read"],"assignment_sources":[{"principal_type":"user","principal_id":"user_one"}]}`
	const prefix = `{"data":[`
	steps := []projectSetupStep{
		{"GET", "/organization/projects", "", 200, `{"data":[` + setupProject + `],"has_more":false}`},
		{"GET", "/organization/users/user_one/roles", "", 200, prefix + first + `],"has_more":false}`},
		{"GET", "/projects/proj_created/users/user_one/roles", "", 200, prefix + first + "," + strings.ReplaceAll(first, `"read"`, `"write"`) + `],"has_more":false}`},
	}
	srv := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
	got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + srv.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}, "openai", "org", "access", "explain", "--project", "proj_created", "--user-id", "user_one", "--format", "json")
	require.NotZero(t, got.code)
	var report struct {
		Scopes []struct {
			Roles  []json.RawMessage
			Status string
		}
	}
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
	require.Len(t, report.Scopes, 2)
	for _, scope := range report.Scopes {
		require.Empty(t, scope.Roles)
		require.Equal(t, "partial", scope.Status)
	}
	require.NotContains(t, got.stdout, "role_one")
}
