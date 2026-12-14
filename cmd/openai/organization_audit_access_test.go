package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainOrganizationAuditAdditionalOwners(t *testing.T) {
	const empty = `{"data":[],"has_more":false}`
	for _, partial := range []bool{false, true} {
		name := "complete"
		if partial {
			name = "partial membership and mismatched project role"
		}
		t.Run(name, func(t *testing.T) {
			var memberReads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "GET", r.Method)
				assert.Equal(t, "org_fixture", r.Header.Get("OpenAI-Organization"))
				assert.Equal(t, "Bearer synthetic-inventory-admin-key", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				after := r.URL.Query().Get("after")
				result := empty
				switch r.URL.Path {
				case "/organization/projects/proj_example/api_keys":
					assert.Equal(t, "inactive", r.URL.Query().Get("owner_project_access"))
				case "/organization/projects/proj_example/users":
					result = `{"data":[{"id":"user_direct","object":"organization.project.user","role":"owner"}],"has_more":false}`
				case "/organization/projects/proj_example/spend_alerts":
				case "/organization/spend_alerts":
					assert.Equal(t, "1", r.URL.Query().Get("limit"))
					result = `{"data":[{"id":"alert_example","object":"organization.spend_alert"}],"has_more":true}`
				case "/organization/users":
					if after == "" {
						result = `{"data":[{"id":"user_allowed","object":"organization.user","role":"owner"}],"has_more":true,"last_id":"users/+"}`
					} else {
						assert.Equal(t, "users/+", after)
						result = `{"data":[{"id":"user_org","object":"organization.user","role":"owner"},{"id":"user_reader","object":"organization.user","role":"reader"}],"has_more":false}`
					}
				case "/organization/groups":
					if after == "" {
						result = `{"data":[{"id":"group_custom"}],"has_more":true,"next":"groups/+"}`
					} else {
						assert.Equal(t, "groups/+", after)
						result = `{"data":[{"id":"group_shared"}],"has_more":false}`
					}
				case "/organization/groups/group_custom/roles":
					result = `{"data":[{"id":"role_custom","name":"Owner","predefined_role":false,"resource_type":"api.organization"}],"has_more":false}`
				case "/organization/groups/group_shared/roles":
					result = `{"data":[{"id":"role-api-organization-reader__api-organization__org_fixture","predefined_role":true,"resource_type":"api.organization"},{"id":"role-api-organization-owner__api-organization__org_fixture","predefined_role":true,"resource_type":"api.organization"}],"has_more":false}`
				case "/organization/projects/proj_example/groups":
					result = `{"data":[{"group_id":"group_shared","project_id":"proj_example","object":"project.group"}],"has_more":false}`
				case "/projects/proj_example/groups/group_shared/roles":
					if after == "" {
						result = `{"data":[{"id":"role_example","name":"Owner","predefined_role":false,"resource_type":"api.project"}],"has_more":true,"next":"roles/+"}`
					} else {
						assert.Equal(t, "roles/+", after)
						result = `{"data":[{"id":"role-api-project-owner","predefined_role":true,"resource_type":"api.project"}],"has_more":false}`
						if partial {
							result = `{"data":[{"id":"role-api-project-owner__api-project__proj_other","predefined_role":true,"resource_type":"api.project"}],"has_more":false}`
						}
					}
				case "/organization/groups/group_shared/users":
					memberReads.Add(1)
					if after == "" {
						result = `{"data":[{"id":"user_group","name":"private-marker"}],"has_more":true,"next":"members/+"}`
					} else {
						assert.Equal(t, "members/+", after)
						result = `{"data":[{"id":"user_allowed"},{"id":"user_second"}],"has_more":false}`
						if partial {
							w.WriteHeader(http.StatusForbidden)
							result = `{"error":{"message":"private-marker"}}`
						}
					}
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				_, _ = io.WriteString(w, result)
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "audit", "--project-id", "proj_example", "--allowed-owner", "user_allowed", "--include-inherited", "--organization", "org_fixture", "--organization-alerts", "--format", "json")
			require.Equal(t, int32(2), memberReads.Load(), got.stderr+got.stdout)
			assert.NotContains(t, got.stdout+got.stderr, "private-marker")
			assert.NotContains(t, got.stdout+got.stderr, "org_fixture")
			var report struct {
				Direct     json.RawMessage `json:"unexpected_owners"`
				Additional json.RawMessage `json:"additional_owner_assignments"`
				Unknown    json.RawMessage `json:"unknown"`
				Alerts     string          `json:"organization_spend_alerts"`
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
			assert.Equal(t, "present", report.Alerts)
			assert.Contains(t, got.stdout, `"check":"project_spend_alerts","status":"missing"`)
			assert.JSONEq(t, `[{"project_id":"proj_example","user_id":"user_direct"}]`, string(report.Direct))
			if partial {
				require.Equal(t, 1, got.code)
				assert.JSONEq(t, `[{"scope":"organization","user_id":"user_org"},{"scope":"organization","group_id":"group_shared","user_id":"user_group"}]`, string(report.Additional))
				assert.JSONEq(t, `[
     {"stage":"organization_group_members","group_id":"group_shared","reason":"access_denied","http_status":403},
     {"stage":"project_group_roles","project_id":"proj_example","group_id":"group_shared","reason":"invalid_record"}
    ]`, string(report.Unknown))
				return
			}
			require.Equal(t, 0, got.code, got.stderr+got.stdout)
			assert.JSONEq(t, `[]`, string(report.Unknown))
			assert.JSONEq(t, `[
    {"scope":"organization","user_id":"user_org"},
    {"scope":"organization","group_id":"group_shared","user_id":"user_group"},
    {"scope":"organization","group_id":"group_shared","user_id":"user_second"},
    {"scope":"project","project_id":"proj_example","group_id":"group_shared","user_id":"user_group"},
    {"scope":"project","project_id":"proj_example","group_id":"group_shared","user_id":"user_second"}
   ]`, string(report.Additional))
		})
	}
}

func TestMainOrganizationAuditSharesOwnerEvidence(t *testing.T) {
	const empty = `{"data":[],"has_more":false}`
	const group = `{"data":[{"group_id":"group_a","project_id":"proj_a","object":"project.group"}],"has_more":false}`
	const missingRole = `{"data":[{"id":"user_a","object":"organization.project.user"}],"has_more":false}`
	for _, tc := range []struct {
		name, users, groups, access, gap string
	}{
		{"all empty", empty, empty, "missing", ""},
		{"role missing", missingRole, empty, "present", "project_user_roles"},
		{"users denied", "denied", empty, "unknown", "project_user_roles"},
		{"groups denied", empty, "denied", "unknown", "project_groups"},
		{"group confirms access despite denied users", "denied", group, "present", "project_user_roles"},
		{"conflicting member type", empty, group, "present", "project_group_members"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var userReads, groupReads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "GET", r.Method)
				w.Header().Set("Content-Type", "application/json")
				result := empty
				switch r.URL.Path {
				case "/organization/projects/proj_a/users":
					userReads.Add(1)
					assert.Equal(t, "100", r.URL.Query().Get("limit"))
					result = tc.users
				case "/organization/projects/proj_a/groups":
					groupReads.Add(1)
					assert.Equal(t, "100", r.URL.Query().Get("limit"))
					result = tc.groups
				case "/projects/proj_a/groups/group_a/roles":
					result = `{"data":[{"id":"role-api-project-owner","resource_type":"api.project","predefined_role":true}],"has_more":false}`
				case "/organization/groups/group_a/users":
					result = `{"data":[{"id":"user_member"}],"has_more":false}`
					if tc.gap == "project_group_members" {
						result = `{"data":[{"id":"user_member"},{"id":"wrong_member","object":"organization.project"}],"has_more":false}`
					}
				case "/organization/projects/proj_a/service_accounts":
					assert.NotEqual(t, "present", tc.access)
				case "/organization/projects/proj_a/api_keys", "/organization/projects/proj_a/spend_alerts", "/organization/groups", "/organization/users":
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				if result == "denied" {
					w.WriteHeader(http.StatusForbidden)
					result = `{"error":{"message":"private-marker"}}`
				}
				_, _ = io.WriteString(w, result)
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "audit", "--project-id", "proj_a", "--allowed-owner", "user_allowed", "--include-inherited", "--format", "json")
			require.Equal(t, int32(1), userReads.Load())
			require.Equal(t, int32(1), groupReads.Load())
			assert.NotContains(t, got.stdout+got.stderr, "private-marker")
			assert.NotContains(t, got.stdout+got.stderr, "wrong_member")
			var report struct {
				Health     []struct{ Check, Status string }
				Unknown    []struct{ Stage string }
				Additional json.RawMessage `json:"additional_owner_assignments"`
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
			assert.Contains(t, report.Health, struct{ Check, Status string }{"project_access_assignments", tc.access})
			if tc.groups == group {
				assert.JSONEq(t, `[{"scope":"project","project_id":"proj_a","group_id":"group_a","user_id":"user_member"}]`, string(report.Additional))
			}
			if tc.gap == "" {
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, report.Unknown)
			} else {
				require.Equal(t, 1, got.code, got.stderr)
				require.Len(t, report.Unknown, 1)
				assert.Equal(t, tc.gap, report.Unknown[0].Stage)
			}
		})
	}
}

func TestMainOrganizationAuditOrgAlerts(t *testing.T) {
	for _, tc := range []struct {
		name, body, status string
		code               int
	}{
		{"empty", `{"data":[],"has_more":false}`, "missing", 0},
		{"incomplete", `{"data":[],"has_more":true}`, "unknown", 1},
		{"project alert", `{"data":[{"id":"alert_x","object":"project.spend_alert"}],"has_more":false}`, "unknown", 1},
		{"denied", "forbidden", "unknown", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var alerts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "GET", r.Method)
				w.Header().Set("Content-Type", "application/json")
				result := `{"data":[],"has_more":false}`
				switch r.URL.Path {
				case "/organization/projects":
					result = `{"data":[{"id":"proj_one"},{"id":"proj_two"}],"has_more":false}`
				case "/organization/projects/proj_one/api_keys", "/organization/projects/proj_two/api_keys":
				case "/organization/spend_alerts":
					alerts.Add(1)
					result = tc.body
					if result == "forbidden" {
						w.WriteHeader(http.StatusForbidden)
						result = `{"error":{"message":"private-marker"}}`
					}
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				_, _ = io.WriteString(w, result)
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "audit", "--organization-alerts")
			require.Equal(t, tc.code, got.code, got.stderr+got.stdout)
			assert.Equal(t, int32(1), alerts.Load())
			assert.Contains(t, got.stdout, "Organization spend alerts: "+tc.status)
			assert.NotContains(t, got.stdout+got.stderr, "private-marker")
			assert.NotContains(t, got.stdout, "Project configuration")
		})
	}
}

func TestMainOrganizationAuditIncludeInheritedRequiresOwners(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected path %s", r.URL.Path)
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "audit", "--include-inherited")
	require.NotZero(t, got.code)
	assert.Contains(t, got.stderr, "--allowed-owner")
	help := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "help", "--all", "org", "audit")
	require.Zero(t, help.code, help.stderr)
	assert.Contains(t, help.stdout, "--include-inherited")
	assert.Contains(t, help.stdout, "--organization-alerts")
}

func TestMainOrganizationAuditUnverifiedGroupRoles(t *testing.T) {
	var roleReads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		w.Header().Set("Content-Type", "application/json")
		result := `{"data":[],"has_more":false}`
		switch r.URL.Path {
		case "/organization/projects", "/organization/users":
		case "/organization/groups":
			result = `{"data":[{"id":"group_scoped"},{"id":"group_incomplete"},{"id":"group_valid"}],"has_more":false}`
		case "/organization/groups/group_scoped/roles":
			result = `{"data":[{"id":"role-api-organization-owner__api-organization__org_other","predefined_role":true,"resource_type":"api.organization"}],"has_more":false}`
		case "/organization/groups/group_incomplete/roles":
			reads := roleReads.Add(1)
			if reads > 2 {
				t.Error("cursor repeated")
				break
			}
			result = `{"data":[],"has_more":true,"next":"same"}`
		case "/organization/groups/group_valid/roles":
			result = `{"data":[{"id":"role-api-organization-owner","predefined_role":true,"resource_type":"api.organization"}],"has_more":false}`
		case "/organization/groups/group_valid/users":
			result = `{"data":[{"id":"user_confirmed"}],"has_more":false}`
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, result)
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "audit", "--allowed-owner", "user_allowed", "--include-inherited")
	require.Equal(t, 1, got.code, got.stderr+got.stdout)
	assert.Equal(t, int32(2), roleReads.Load())
	assert.Contains(t, got.stdout, "Organization · group group_valid · user user_confirmed")
	assert.Contains(t, got.stdout, "group group_scoped · Use --organization ORG_ID")
	assert.Contains(t, got.stdout, "group group_incomplete · The list did not advance.")
	assert.NotContains(t, got.stdout+got.stderr, "org_other")
}

func TestMainOrganizationAuditProtectsConfiguredCredentials(t *testing.T) {
	const marker = "privateFixturePassword"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("audit sent a request with a credential in an identifier")
	}))
	defer server.Close()
	basic := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("synthetic:"+marker))
	for _, flag := range []string{"--project-id", "--allowed-owner"} {
		got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "--header", basic, "org", "audit", flag, marker)
		require.NotZero(t, got.code)
		require.NotContains(t, got.stdout+got.stderr, marker)
	}
}

func TestMainOrganizationAuditShortCredentialInID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/organization/projects/proj_one/api_keys", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"key_one","owner_project_access":"inactive"}],"has_more":false}`)
	}))
	defer server.Close()
	env := append(keyInventoryEnv(server), "OPENAI_ADMIN_KEY=one", "OPENAI_WEBHOOK_SECRET=k")
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "org", "audit", "--project-id", "proj_one", "--format", "json")
	require.Zero(t, got.code, got.stderr)
	require.Contains(t, got.stdout, "key_one")
	for _, exact := range []string{"one", "k"} {
		got = runMainDispatchWithEnv(t, "bash", env, "openai", "org", "audit", "--project-id", exact)
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
	}
}

func TestMainOrganizationAuditContradictoryGroupEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, group, role, stage string
	}{
		{"object", `{"id":"group_demo","object":"organization.user"}`, "role-api-organization-owner", "organization_groups"},
		{"wrong suffix", `{"id":"group_demo","object":"group"}`, "role-api-organization-owner__api-project__proj_one", "organization_group_roles"},
		{"predefined scope", `{"id":"group_demo","object":"group"}`, "role-api-project-owner", "organization_group_roles"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var data string
				switch r.URL.Path {
				case "/organization/projects", "/organization/users":
				case "/organization/groups":
					data = tc.group
				case "/organization/groups/group_demo/roles":
					data = `{"id":"` + tc.role + `","resource_type":"api.organization","predefined_role":true}`
				default:
					t.Errorf("unexpected read %s", r.URL.Path)
				}
				_, _ = io.WriteString(w, `{"data":[`+data+`],"has_more":false}`)
			}))
			defer srv.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(srv), "openai", "org", "audit", "--allowed-owner", "user_allowed", "--include-inherited", "--format", "json")
			require.Equal(t, 1, got.code, got.stderr+got.stdout)
			var result struct {
				Owners  []json.RawMessage                `json:"additional_owner_assignments"`
				Unknown []struct{ Stage, Reason string } `json:"unknown"`
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &result))
			require.NotNil(t, result.Owners)
			require.Empty(t, result.Owners)
			require.Len(t, result.Unknown, 1)
			require.Equal(t, tc.stage, result.Unknown[0].Stage)
			require.Equal(t, "invalid_record", result.Unknown[0].Reason)
		})
	}
}
