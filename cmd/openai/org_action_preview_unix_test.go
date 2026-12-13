//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMainOrgActionConfirmationTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix terminal test")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	create := projectSetupStep{"POST", "/organization/projects", `{"name":"production","residency":"EU_STORAGE_PROCESSING"}`, 200, orgCommandProject}
	lookup := projectSetupStep{"GET", "/organization/projects", "", 200, orgCommandProjects}
	const roleID = "role-api-project-owner__api-project__proj_created"
	const role = `{"id":"` + roleID + `","name":"Project Owner","resource_type":"api.project","predefined_role":true}`
	grantLookups := []projectSetupStep{
		lookup,
		{"GET", "/organization/groups", "", 200, `{"data":[{"id":"group_1","name":"engineering"}],"has_more":false}`},
		{"GET", "/projects/proj_created/roles", "", 200, `{"data":[` + role + `],"has_more":false}`},
	}
	for _, tc := range []struct {
		name, command, answer, target, outcome string
		steps                                  []projectSetupStep
	}{
		{"preview archive", "projects archive proj_demo --dry-run", "", "", "Archive project: proj_demo", nil},
		{"preview removal", "projects users delete proj_demo user_demo --dry-run", "", "", "Remove member: user_demo", nil},
		{"pretty removal without terminal dimensions", "projects users delete proj_demo user_demo --dry-run --format pretty", "", "", "user_demo", nil},
		{"decline project", "admin org projects create production --geography eu", "\n", "Residency: EU_STORAGE_PROCESSING", "Canceled.", nil},
		{"decline quiet invite", "--quiet org members invite alex@example.test --project production", "n\n", "Invite: alex@example.test", "Canceled.", []projectSetupStep{lookup}},
		{"decline invite", "org members invite alex@example.test --project production", "n\n", "Invite: alex@example.test", "Canceled.", []projectSetupStep{lookup}},
		{"decline grant", "org groups grant engineering --project production --role owner", "no\n", "Grant project role: owner", "Canceled.", grantLookups},
		{"approve grant", "org groups grant engineering --project production --role owner", "y\n", "Grant project role: owner", "Verified group group_1", append(grantLookups,
			projectSetupStep{"GET", setupProjectGroups + "/group_1", "", 404, `{"error":{"message":"absent"}}`},
			projectSetupStep{"POST", setupProjectGroups, `{"group_id":"group_1","role":"` + roleID + `"}`, 200, setupGroup},
			projectSetupStep{"GET", "/projects/proj_created/groups/group_1/roles/" + roleID, "", 200, role},
		)},
		{"create", "admin org projects create production --geography eu", "yes\n", "Create project: production", "proj_created", []projectSetupStep{create}},
		{"explicit approval", "admin org projects create production --geography eu --yes", "", "", "proj_created", []projectSetupStep{create}},
		{"machine output", "--format json admin org projects create production --geography eu", "", "", "proj_created", []projectSetupStep{create}},
		{"pending invite", "org members invite alex@example.test --project production", "y\n", "Organization role: reader", "admin invites retrieve --invite-id invite_1", []projectSetupStep{
			{"GET", "/organization/projects", "", 200, orgCommandProjects},
			{"GET", "/organization/invites", "", 200, `{"data":[` + setupInvite + `],"has_more":false}`},
			{"GET", "/organization/invites/invite_1", "", 200, setupInvite},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := projectSetupServer(t, tc.steps, "Bearer "+setupAdminKey)
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			args := append([]string{"testdata/destructive_confirmation.py", binary, tc.answer}, strings.Fields(tc.command)...)
			process := exec.CommandContext(ctx, python, args...)
			process.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "TERM=xterm", "NO_COLOR=1", "OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey, "OPENAI_ORG_ID=org_demo", "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1"}
			output, err := process.CombinedOutput()
			require.NoError(t, err, "%s", output)
			var result struct {
				Exit       int
				Transcript string
			}
			require.NoError(t, json.Unmarshal(output, &result))
			require.NotContains(t, result.Transcript, setupAdminKey)
			require.Zero(t, result.Exit, result.Transcript)
			if tc.answer != "" {
				require.Contains(t, result.Transcript, tc.target)
				prompt, _, _ := strings.Cut(result.Transcript, "Apply this change?")
				if strings.Contains(tc.command, "--project production") {
					require.Contains(t, prompt, "Project: production (proj_created)")
				}
				if strings.Contains(tc.command, "groups grant") {
					require.Contains(t, prompt, "Group: engineering (group_1)")
					require.Contains(t, prompt, "Grant project role: owner ("+roleID+")")
				}
				require.Contains(t, result.Transcript, "Organization: org_demo")
				require.Equal(t, 1, strings.Count(result.Transcript, "Apply this change? [y/N]"))
			} else {
				require.NotContains(t, result.Transcript, "[y/N]")
			}
			require.Contains(t, result.Transcript, tc.outcome)
			if tc.name == "approve grant" || tc.name == "pending invite" {
				require.Equal(t, 1, strings.Count(result.Transcript, "same credentials and connection options"))
			}
		})
	}
}
