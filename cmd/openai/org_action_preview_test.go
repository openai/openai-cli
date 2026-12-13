package main

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainOrgActionPreviewsOffline(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ORG_ID=org_env"}
	for _, tc := range []struct{ name, args, want string }{
		{"project", "admin org projects create production --geography eu", `{"dry_run":true,"action":"create","organization_id":"org_selected","project":"production","residency":"EU_STORAGE_PROCESSING"}`},
		{"explicit configuration", "admin org projects create --name production --residency GLOBAL --external-key-id ek_123", `{"dry_run":true,"action":"create","organization_id":"org_selected","project":"production","residency":"GLOBAL","external_key_id":"ek_123"}`},
		{"invite", "org members invite alice@example.com --project production", `{"dry_run":true,"action":"invite","organization_id":"org_selected","project":"production","email":"alice@example.com","organization_role":"reader","role":"member"}`},
		{"grant", "org groups grant engineering --project proj_demo --role owner", `{"dry_run":true,"action":"grant","organization_id":"org_selected","project":"proj_demo","group":"engineering","role":"owner"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"openai", "--organization", "org_selected", "--format", "json"}, strings.Fields(tc.args)...)
			got := runMainDispatchWithEnv(t, "bash", env, append(args, "--dry-run")...)
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, tc.want, got.stdout)
			got = runMainDispatchWithEnv(t, "bash", env, append(args, "--dry-run", "--yes")...)
			require.Equal(t, 3, got.code, got.stderr)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "Choose --dry-run")
		})
	}
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--organization", "org_cli", "--header", "OpenAI-Organization: org_header", "org", "groups", "grant", "eng", "--project", "sample", "--dry-run")
	require.Zero(t, got.code, got.stderr)
	require.Contains(t, got.stdout, "Organization: org_header")
	require.Contains(t, got.stdout, "No API requests")
	require.Contains(t, got.stdout, "Grant project role: member")
}

func TestMainOrgActionPipedPreview(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	file, err := os.CreateTemp(t.TempDir(), "stdin")
	require.NoError(t, err)
	defer file.Close()
	_, err = file.WriteString(`{"name":"piped","geography":"eu","extra":"never-display-this"}`)
	require.NoError(t, err)
	_, err = file.Seek(0, 0)
	require.NoError(t, err)
	got := runMainDispatchWithStdin(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL}, file, "openai", "admin", "org", "projects", "create", "--dry-run", "--format", "json")
	require.Zero(t, got.code, got.stderr)
	require.JSONEq(t, `{"dry_run":true,"action":"create","project":"piped","residency":"EU_STORAGE_PROCESSING","additional_fields":1}`, got.stdout)
	require.NotContains(t, got.stdout+got.stderr, "never-display-this")
}

func TestMainOrgActionPreviewRejectsInvalidInput(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	secret := "sk-admin-" + strings.Repeat("A", 35)
	for _, command := range []string{
		"admin org projects create production --geography eu --residency GLOBAL",
		"admin org projects create production --name something",
		"admin org projects create production --external-key-id " + secret,
		"org members invite someone --project production",
		"org members invite alice@example.com --project production --role admin",
		"org groups grant sales --project " + secret,
		"org groups grant sales --project production --role " + setupAdminKey,
	} {
		args := append(strings.Fields(command), "--dry-run")
		got := runOrgCommand(t, server, args...)
		require.Equal(t, 3, got.code, command+" "+got.stderr)
		require.Empty(t, got.stdout)
		require.NotContains(t, got.stderr, secret)
	}
}

func TestMainOrgActionYesKeepsResponseAndRejectsRedirectReplay(t *testing.T) {
	server := projectSetupServer(t, []projectSetupStep{{"POST", "/organization/projects", `{"name":"production","residency":"EU_STORAGE_PROCESSING"}`, 200, orgCommandProject}}, "Bearer "+setupAdminKey)
	got := runOrgCommand(t, server, "admin", "org", "projects", "create", "production", "--geography", "eu", "--yes")
	require.Zero(t, got.code, got.stderr)
	require.JSONEq(t, orgCommandProject, got.stdout)
	var requests atomic.Int32
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	got = runOrgCommand(t, redir, "admin", "org", "projects", "create", "production", "--yes")
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.EqualValues(t, 1, requests.Load())
}

func TestMainOrgActionHelpAndTransforms(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	env := []string{"OPENAI_BASE_URL=" + server.URL}
	for _, command := range []string{"admin org projects create", "org members invite", "org groups grant"} {
		args := append([]string{"openai"}, strings.Fields(command)...)
		got := runMainDispatchWithEnv(t, "bash", env, append(args, "--help")...)
		require.Zero(t, got.code, got.stderr)
		require.Contains(t, got.stdout, "--dry-run")
		require.Contains(t, got.stdout, "--yes")
		require.Contains(t, strings.Join(strings.Fields(got.stdout), " "), "without prompting")
		if strings.HasPrefix(command, "org ") {
			require.Contains(t, got.stdout, "--project NAME_OR_ID")
		}
	}
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--format", "json", "--transform", "project", "org", "groups", "grant", "engineering", "--project", "proj_demo", "--dry-run")
	require.Zero(t, got.code, got.stderr)
	require.JSONEq(t, `"proj_demo"`, got.stdout)
}

func TestMainOrgActionPreviewProtectsConfiguredCredentials(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	const marker = "syntheticPrivateMarker"
	basic := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("synthetic-user:"+marker))
	for _, tc := range []struct {
		name, config   string
		flags, command []string
	}{
		{"URL token in project", "OPENAI_BASE_URL=" + server.URL + "?token=" + marker, nil, []string{"admin", "org", "projects", "create", marker}},
		{"URL password in role", "OPENAI_BASE_URL=" + strings.Replace(server.URL, "http://", "http://user:"+marker+"@", 1), nil, []string{"org", "groups", "grant", "eng", "--project", "production", "--role", marker}},
		{"Basic password in group", "OPENAI_CUSTOM_HEADERS=" + basic, nil, []string{"org", "groups", "grant", marker, "--project", "production"}},
		{"Basic password in email", "", []string{"--header", basic}, []string{"org", "members", "invite", marker + "@example.test", "--project", "production"}},
		{"resolved organization", "OPENAI_CUSTOM_HEADERS=" + basic, []string{"--organization", "org_default", "--header", "OpenAI-Organization: org_" + marker}, []string{"org", "groups", "grant", "eng", "--project", "production"}},
		{"external key", "OPENAI_CUSTOM_HEADERS=X-Api-Key: " + marker, nil, []string{"admin", "org", "projects", "create", "production", "--external-key-id", marker}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := []string{"OPENAI_BASE_URL=" + server.URL}
			if tc.config != "" {
				env = append(env, tc.config)
			}
			for _, format := range []string{"text", "json"} {
				args := append([]string{"openai", "--format", format}, tc.flags...)
				args = append(args, tc.command...)
				got := runMainDispatchWithEnv(t, "bash", env, append(args, "--dry-run")...)
				require.NotContains(t, got.stdout+got.stderr, marker)
				require.Equal(t, 3, got.code, got.stderr)
				require.Empty(t, got.stdout)
			}
		})
	}
}

func TestMainOrgActionMissingIDsDoNotSelectNames(t *testing.T) {
	projects := projectSetupStep{"GET", "/organization/projects", "", 200, orgCommandProjects}
	groups := projectSetupStep{"GET", "/organization/groups", "", 200, `{"data":[{"id":"group_1","name":"engineering"}],"has_more":false}`}
	for _, target := range []string{"group_previous", "0123456789abcdef0123456789abcdef", "TenantGroup_old", "ttngrp_old", "tenantgrp_old"} {
		t.Run(target, func(t *testing.T) {
			server := projectSetupServer(t, []projectSetupStep{projects, {"GET", "/organization/groups", "", 200, `{"data":[{"id":"group_other","name":"` + target + `"}],"has_more":false}`}}, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, "org", "groups", "grant", target, "--project", "production", "--yes")
			require.NotZero(t, got.code)
			require.Contains(t, got.stderr, "No visible group matches that ID")
		})
	}
	for _, target := range []string{"role_previous", "role_proj_created~abcdef", "role-api-project-owner__api-project__proj_else"} {
		t.Run(target, func(t *testing.T) {
			server := projectSetupServer(t, []projectSetupStep{projects, groups, {"GET", "/projects/proj_created/roles", "", 200, `{"data":[{"id":"role_other","name":"` + target + `","resource_type":"api.project"}],"has_more":false}`}}, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, "org", "groups", "grant", "engineering", "--project", "production", "--role", target)
			require.NotZero(t, got.code)
			require.Contains(t, got.stderr, "No visible project role matches that ID")
		})
	}
}

func TestMainOrgActionCustomRoleScope(t *testing.T) {
	for _, project := range []string{"proj_created", "proj_else"} {
		t.Run(project, func(t *testing.T) {
			id := "role_" + project + "~0123456789abcdef0123456789abcdef"
			role := `{"id":"` + id + `","name":"Billing","resource_type":"api.project","predefined_role":false}`
			steps := []projectSetupStep{
				{"GET", "/organization/projects", "", 200, orgCommandProjects},
				{"GET", "/organization/groups", "", 200, `{"data":[{"id":"group_1","name":"engineering"}],"has_more":false}`},
				{"GET", "/projects/proj_created/roles", "", 200, `{"data":[` + role + `],"has_more":false}`},
			}
			if project == "proj_created" {
				steps = append(steps, projectSetupStep{"GET", setupProjectGroups + "/group_1", "", 404, `{"error":{"message":"absent"}}`},
					projectSetupStep{"POST", setupProjectGroups, `{"group_id":"group_1","role":"` + id + `"}`, 200, setupGroup},
					projectSetupStep{"GET", "/projects/proj_created/groups/group_1/roles/" + id, "", 200, role})
			}
			server := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, "org", "groups", "grant", "engineering", "--project", "production", "--role", "Billing", "--yes")
			if project == "proj_created" {
				require.Zero(t, got.code, got.stderr)
				require.Contains(t, got.stdout, id)
			} else {
				require.NotZero(t, got.code)
				require.Contains(t, got.stderr, "No visible project role")
			}
		})
	}
}

func TestMainOrgActionProjectRoleScope(t *testing.T) {
	for _, role := range []string{"role_proj_two~0123456789abcdef0123456789abcdef", "role_proj_one~short", "role-api-project-owner__api-project__proj_two"} {
		for _, mode := range []string{"--dry-run", "--yes"} {
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=synthetic-admin"}, "openai", "org", "groups", "grant", "engineering", "--project", "proj_one", "--role", role, mode)
			if got.code != 3 || got.stdout != "" || !strings.Contains(got.stderr, "project scope") {
				t.Fatalf("expected local scope rejection for %s %s: %+v", role, mode, got)
			}
		}
	}
	got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=one", "OPENAI_WEBHOOK_SECRET=k"}, "openai", "org", "groups", "grant", "marketing", "--project", "proj_one", "--dry-run")
	if got.code != 0 || !strings.Contains(got.stdout, "proj_one") {
		t.Fatalf("short credentials must not mask unrelated IDs: %+v", got)
	}
}
