package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	auditProjectPath = "/organization/projects/proj_demo/"
	auditUserRoles   = "/projects/proj_demo/users/user_a/roles"
	auditGroupRoles  = "/projects/proj_demo/groups/group_a/roles"
	auditEmptyPage   = `{"object":"list","data":[],"has_more":false}`
	auditUserRole    = `{"id":"role_user","name":"private-marker","resource_type":"api.project","predefined_role":false,"permissions":["files.write","private.read"],"assignment_sources":null,"metadata":{"permissions":["api.files.write"]}}`
	auditGroupRole   = `{"id":"role_group","name":"private-marker","resource_type":"api.project","predefined_role":false,"permissions":["api.files.write","FILES.WRITE","files.write.extra"],"assignment_sources":[{"principal_type":"group","principal_id":"group_a"}]}`
)

func auditPermissionPages() map[string]string {
	return map[string]string{
		auditProjectPath + "api_keys":     auditEmptyPage,
		auditProjectPath + "spend_alerts": auditEmptyPage,
		auditProjectPath + "users":        `{"data":[{"object":"organization.project.user","id":"user_a","role":"member"}],"has_more":false}`,
		auditProjectPath + "groups":       `{"data":[{"object":"project.group","project_id":"proj_demo","group_id":"group_a"}],"has_more":false}`,
		auditUserRoles:                    `{"data":[` + auditUserRole + `],"has_more":false}`,
		auditGroupRoles:                   `{"data":[` + auditGroupRole + `],"has_more":false}`,
	}
}

// Consume each page exactly once, without constraining the order of independent reads.
func runAuditPermissionReview(t *testing.T, root string, pages map[string]string, flags ...string) mainDispatchResult {
	t.Helper()
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "Bearer synthetic-inventory-admin-key", r.Header.Get("Authorization"))
		key := r.URL.Path
		if after := r.URL.Query().Get("after"); after != "" {
			key += "?after=" + after
		}
		mu.Lock()
		page, ok := pages[key]
		delete(pages, key)
		mu.Unlock()
		if !ok {
			t.Errorf("unexpected or repeated read: %s", key)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch page {
		case "denied":
			w.WriteHeader(http.StatusForbidden)
			page = `{"error":{"message":"private-marker"}}`
		case "not_found":
			w.WriteHeader(http.StatusNotFound)
			page = `{"error":{"message":"User not found for project: private-marker"}}`
		}
		_, _ = io.WriteString(w, page)
	}))
	defer func() {
		srv.Close()
		assert.Empty(t, pages, "missing reads")
	}()
	args := append([]string{"openai", root, "audit", "--project-id=proj_demo"}, flags...)
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(srv), args...)
	for _, marker := range []string{"private-marker", "private.read", "FILES.WRITE", "files.write.extra", "synthetic-inventory-admin-key"} {
		assert.NotContains(t, got.stdout+got.stderr, marker)
	}
	return got
}

func TestMainOrganizationAuditPermissionMatches(t *testing.T) {
	flags := []string{"--review-permission", "files.write", "--review-permission=api.files.write", "--review-permission=files.write"}
	got := runAuditPermissionReview(t, "org", auditPermissionPages(), append(flags, "--format=json")...)
	require.Zero(t, got.code, got.stderr)
	var report struct {
		Findings []map[string]string `json:"permission_findings"`
		Unknown  []json.RawMessage
	}
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
	assert.Empty(t, report.Unknown)
	assert.ElementsMatch(t, []map[string]string{
		{"project_id": "proj_demo", "principal_type": "user", "principal_id": "user_a", "role_id": "role_user", "permission": "files.write"},
		{"project_id": "proj_demo", "principal_type": "group", "principal_id": "group_a", "role_id": "role_group", "permission": "api.files.write"},
	}, report.Findings)

	got = runAuditPermissionReview(t, "admin", auditPermissionPages(), flags...)
	require.Zero(t, got.code, got.stderr)
	for _, want := range []string{
		"role_user", "role_group", "files.write", "api.files.write",
		"openai org access explain --project=proj_demo --user-id=user_a",
		"openai org access explain --project=proj_demo --group-id=group_a",
	} {
		assert.Contains(t, got.stdout, want)
	}
}

func TestMainOrganizationAuditUserRoleNotFound(t *testing.T) {
	pages := func() map[string]string {
		p := auditPermissionPages()
		p[auditProjectPath+"users"] = `{"data":[
			{"object":"organization.project.user","id":"user_a","role":"owner"},
			{"object":"organization.project.user","id":"user_b","role":"owner"}
		],"has_more":false}`
		p[auditUserRoles] = "not_found"
		p["/projects/proj_demo/users/user_b/roles"] = "not_found"
		return p
	}
	const permission = "--review-permission=api.files.write"
	got := runAuditPermissionReview(t, "org", pages(), permission)
	require.Equal(t, 1, got.code)
	assert.Contains(t, got.stdout, "Coverage: partial")
	assert.Contains(t, got.stdout, "role_group")
	for _, user := range []string{"user_a", "user_b"} {
		assert.Contains(t, got.stdout, "Project proj_demo · user "+user+" · HTTP 404. The CLI could not verify all project permissions.")
	}
	assert.Equal(t, 1, strings.Count(got.stdout, "Users can inherit access from their organization."))
	assert.NotContains(t, got.stdout, "Confirm the user exists")
	assert.Contains(t, got.stdout, "openai org access explain --project=proj_demo --user-id=user_a")

	got = runAuditPermissionReview(t, "admin", pages(), permission, "--format=json", "--format-error=json")
	require.Equal(t, 1, got.code)
	var report map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
	assert.JSONEq(t, `[
		{"stage":"project_user_permissions","project_id":"proj_demo","user_id":"user_a","reason":"not_found","http_status":404},
		{"stage":"project_user_permissions","project_id":"proj_demo","user_id":"user_b","reason":"not_found","http_status":404}
	]`, string(report["unknown"]))
	assert.JSONEq(t, `{"message":"Organization audit incomplete. Review the checks marked unknown in the report."}`, got.stderr)

	other := auditPermissionPages()
	other[auditUserRoles] = "denied"
	other[auditGroupRoles] = "not_found"
	got = runAuditPermissionReview(t, "admin", other, permission)
	require.Equal(t, 1, got.code)
	assert.Contains(t, got.stdout, "HTTP 403. Check Admin API read permissions.")
	assert.Contains(t, got.stdout, "HTTP 404. Confirm the group exists and is visible.")
	assert.NotContains(t, got.stdout, "inherit access")
}

func TestMainOrganizationAuditPermissionReviewIsOptional(t *testing.T) {
	got := runAuditPermissionReview(t, "org", map[string]string{auditProjectPath + "api_keys": auditEmptyPage}, "--format=json")
	require.Zero(t, got.code, got.stderr)
	assert.NotContains(t, got.stdout, "permission_findings")

	got = runAuditPermissionReview(t, "admin", auditPermissionPages(), "--review-permission=files.read", "--format=json")
	require.Zero(t, got.code, got.stderr)
	var report map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
	assert.JSONEq(t, "[]", string(report["permission_findings"]))

	for _, value := range []string{"", "@private-marker", "synthetic-inventory-admin-key"} {
		got = runAuditPermissionReview(t, "org", nil, "--review-permission="+value)
		assert.NotZero(t, got.code)
		assert.Empty(t, got.stdout)
	}
}

func TestMainOrganizationAuditPermissionOwnerReuse(t *testing.T) {
	pages := auditPermissionPages()
	pages["/organization/users"] = auditEmptyPage
	pages["/organization/groups"] = `{"data":[{"id":"group_org","object":"group"}],"has_more":false}`
	pages["/organization/groups/group_org/roles"] = `{"data":[{"id":"role-api-organization-reader__api-organization__org_example","resource_type":"api.organization","predefined_role":true}],"has_more":false}`
	pages[auditProjectPath+"users?after=users/+"] = pages[auditProjectPath+"users"]
	pages[auditProjectPath+"users"] = `{"data":[{"object":"organization.project.user","id":"user_allowed","role":"owner"}],"has_more":true,"last_id":"users/+"}`
	pages["/projects/proj_demo/users/user_allowed/roles"] = auditEmptyPage
	pages[auditGroupRoles] = `{"data":[` + auditGroupRole + `],"has_more":true,"next":"groups/+"}`
	pages[auditGroupRoles+"?after=groups/+"] = `{"data":[{"id":"role-api-project-owner","name":"Owner","resource_type":"api.project","predefined_role":true,"permissions":["models.read"]}],"has_more":false}`
	pages["/organization/groups/group_a/users"] = `{"data":[{"id":"user_outside"}],"has_more":false}`
	got := runAuditPermissionReview(t, "org", pages, "--review-permission=api.files.write",
		"--allowed-owner=user_allowed", "--include-inherited", "--format=json")
	require.Zero(t, got.code, got.stderr)
	var report map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
	assert.JSONEq(t, `[{"project_id":"proj_demo","principal_type":"group","principal_id":"group_a","role_id":"role_group","permission":"api.files.write"}]`, string(report["permission_findings"]))
	assert.JSONEq(t, `[{"scope":"project","project_id":"proj_demo","group_id":"group_a","user_id":"user_outside"}]`, string(report["additional_owner_assignments"]))
	assert.JSONEq(t, "[]", string(report["unexpected_owners"]))
}

func TestMainOrganizationAuditPermissionPartialReads(t *testing.T) {
	const first = `{"data":[` + auditUserRole + `],"has_more":true,"next":"roles/+"}`
	for _, tc := range []struct {
		name, later string
	}{
		{"denied", "denied"},
		{"other project", `{"data":[{"id":"role-api-project-reader__api-project__proj_other","resource_type":"api.project","predefined_role":true,"permissions":["files.write"]}],"has_more":false}`},
		{"missing permissions", `{"data":[{"id":"role_bad","name":"private-marker","resource_type":"api.project","predefined_role":false,"metadata":{"permissions":["files.write"]}}],"has_more":false}`},
		{"malformed permissions", `{"data":[{"id":"role_bad","name":"private-marker","resource_type":"api.project","predefined_role":false,"permissions":[42]}],"has_more":false}`},
		{"wrong scope", `{"data":[{"id":"role_bad","name":"private-marker","resource_type":"api.organization","predefined_role":false,"permissions":["files.write"]}],"has_more":false}`},
		{"stalled", `{"data":[],"has_more":true,"next":"roles/+"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := auditPermissionPages()
			pages[auditUserRoles] = first
			pages[auditUserRoles+"?after=roles/+"] = tc.later
			pages[auditGroupRoles] = "denied"
			got := runAuditPermissionReview(t, "admin", pages, "--review-permission=files.write", "--format=json")
			require.Equal(t, 1, got.code, got.stderr)
			var report struct {
				Findings json.RawMessage `json:"permission_findings"`
				Unknown  []struct {
					Stage  string
					User   string `json:"user_id"`
					Group  string `json:"group_id"`
					Status int    `json:"http_status"`
				}
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
			assert.JSONEq(t, `[{"project_id":"proj_demo","principal_type":"user","principal_id":"user_a","role_id":"role_user","permission":"files.write"}]`, string(report.Findings))
			require.Len(t, report.Unknown, 2)
			stages := map[string]string{}
			for _, gap := range report.Unknown {
				stages[gap.Stage] = gap.User + gap.Group
				if gap.Group != "" || tc.later == "denied" {
					assert.Equal(t, http.StatusForbidden, gap.Status)
				}
			}
			assert.Equal(t, map[string]string{"project_user_permissions": "user_a", "project_group_permissions": "group_a"}, stages)
		})
	}
}

func TestMainOrganizationAuditPermissionIndependentOwnerEvidence(t *testing.T) {
	pages := auditPermissionPages()
	pages["/organization/users"] = auditEmptyPage
	pages["/organization/groups"] = auditEmptyPage
	pages[auditGroupRoles] = `{"data":[{"id":"role_group","resource_type":"api.project","permissions":["files.write"]}],"has_more":false}`
	got := runAuditPermissionReview(t, "org", pages, "--allowed-owner=user_allowed", "--include-inherited", "--review-permission=files.write", "--format=json")
	require.Equal(t, 1, got.code)
	assert.Contains(t, got.stdout, "role_group")
	assert.Contains(t, got.stdout, "project_group_roles")
	assert.NotContains(t, got.stdout, "project_group_permissions")
}

func TestMainOrganizationAuditPermissionReflectedToken(t *testing.T) {
	pages := auditPermissionPages()
	pages[auditUserRoles] = `{"data":[{"id":"private-marker","resource_type":"api.project","permissions":["files.write"]}],"has_more":false}`
	got := runAuditPermissionReview(t, "org", pages, "--header=X-Auth-Token: private-marker", "--review-permission=files.write", "--format=json")
	require.Equal(t, 1, got.code)
	assert.Contains(t, got.stdout, "project_user_permissions")
}

func TestMainOrganizationAuditPrivateIdentifiers(t *testing.T) {
	for _, setting := range []string{"OPENAI_CUSTOM_HEADERS=X-Internal-Key: private-marker", "OPENAI_ORG_ID=private-marker", "OPENAI_CUSTOM_HEADERS=X-Auth-Token: private-marker"} {
		t.Run(strings.Split(setting, ":")[0], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/organization/projects", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"data":[{"object":"organization.project","id":"private-marker","status":"active"}],"has_more":false}`)
			}))
			defer server.Close()
			for _, format := range []string{"text", "json"} {
				got := runMainDispatchWithEnv(t, "bash", append(keyInventoryEnv(server), setting), "openai", "org", "audit", "--format="+format)
				assert.Equal(t, 1, got.code)
				assert.NotContains(t, got.stdout+got.stderr, "private-marker")
			}
		})
	}
	for _, flag := range []string{"--header=X-Internal-Key: private-marker", "--organization=private-marker"} {
		pages := auditPermissionPages()
		pages[auditProjectPath+"users"] = strings.ReplaceAll(pages[auditProjectPath+"users"], "user_a", "private-marker")
		delete(pages, auditUserRoles)
		got := runAuditPermissionReview(t, "org", pages, flag, "--review-permission=files.write")
		require.Equal(t, 1, got.code)
		assert.NotContains(t, got.stdout, "--user-id=")
	}
}

func TestMainOrganizationAuditContradictoryRoleEvidence(t *testing.T) {
	for _, page := range []string{
		`{"data":[],"has_more":false,"last_id":"role_user"}`,
		`{"project_id":"proj_other","data":[` + auditUserRole + `],"has_more":false}`,
		`{"data":[` + strings.Replace(auditUserRole, "{", `{"project_id":"proj_other",`, 1) + `],"has_more":false}`,
	} {
		pages := auditPermissionPages()
		pages[auditUserRoles] = page
		got := runAuditPermissionReview(t, "org", pages, "--review-permission=files.write", "--format=json")
		require.Equal(t, 1, got.code)
		assert.Contains(t, got.stdout, "project_user_permissions")
		assert.NotContains(t, got.stdout, "role_user")
	}
}
