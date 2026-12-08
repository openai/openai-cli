package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainProjectSetupScopedGroupRole(t *testing.T) {
	const id = "role_proj_created~0123456789abcdef0123456789abcdef"
	const role = `{"id":"` + id + `","name":"Billing","resource_type":"api.project","predefined_role":false}`
	for _, route := range []string{"projects setup", "org projects bootstrap"} {
		t.Run(route, func(t *testing.T) {
			commands := append(strings.Fields(route), "--project-id", "proj_created", "--group-id", "group_1", "--group-role-id", id)
			preview := runOrgCommand(t, projectSetupServer(t, nil, ""), append(commands, "--dry-run")...)
			require.Zero(t, preview.code, preview.stderr)
			require.Contains(t, preview.stdout, id)
			server := projectSetupServer(t, []projectSetupStep{
				{"GET", setupExistingProject, "", 200, setupProject},
				{"GET", "/projects/proj_created/roles/" + id, "", 200, role},
				{"GET", setupProjectGroups + "/group_1", "", 404, `{}`},
				{"POST", setupProjectGroups, `{"group_id":"group_1","role":"` + id + `"}`, 200, setupGroup},
				{"GET", "/projects/proj_created/groups/group_1/roles/" + id, "", 200, role},
			}, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, append(commands, "--yes")...)
			require.Zero(t, got.code, got.stderr)
			require.Contains(t, got.stdout, id)
		})
	}
}

func TestMainProjectSetupRejectsInvalidScopesBeforeSettings(t *testing.T) {
	const suffix = "0123456789abcdef0123456789abcdef"
	const scoped = "role_proj_created~" + suffix
	for _, route := range []string{"projects setup", "org projects bootstrap"} {
		t.Run(route, func(t *testing.T) {
			server := projectSetupServer(t, nil, "")
			for _, tc := range []struct{ project, group, role string }{
				{"--name Reports", "group_1", scoped},
				{"--project-id proj_other", "group_1", scoped},
				{"--project-id proj_created", "group_1", "role-api-project-owner__api-project__proj_else"},
				{"--project-id proj_created", "group_1", "role_proj_created~"},
				{"--project-id proj_created", "group_1", "role_proj_created~abcd"},
				{"--project-id proj_created", "group_1", "role_proj_created~" + strings.Repeat("g", 32)},
				{"--project-id proj_created", "group_1", "role_proj_created~~" + suffix},
				{"--project-id proj_created", "group_1", "other_proj_created~" + suffix},
				{"--project-id proj_created", "group_1", "role_proj_created~" + suffix + "/extra"},
				{"--project-id proj_created", scoped, "role_1"},
				{"--project-id " + scoped, "group_1", "role_1"},
			} {
				args := append(strings.Fields(route), strings.Fields(tc.project)...)
				args = append(args, "--group-id", tc.group, "--group-role-id", tc.role, "--monthly-spend-limit-cents", "500", "--yes")
				got := runOrgCommand(t, server, args...)
				require.Equal(t, 3, got.code, got.stderr)
				require.Empty(t, got.stdout)
			}
		})
	}
}
