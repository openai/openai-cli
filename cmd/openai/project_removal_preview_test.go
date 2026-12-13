package main

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var projectRemovalCases = []struct {
	routes []string
	args   []string
	plan   string
	write  projectSetupStep
}{
	{
		routes: []string{"projects archive", "admin projects archive", "admin organization projects archive", "admin:organization:projects archive"},
		args:   []string{"proj_demo", "--project-id proj_old --project-id proj_demo"},
		plan:   `{"dry_run":true,"action":"archive","organization_id":"org_target","project":"proj_demo"}`,
		write:  projectSetupStep{"POST", "/organization/projects/proj_demo/archive", "", 200, projectLifecycleArchived},
	},
	{
		routes: []string{"projects users delete", "admin projects users delete", "admin organization projects users delete", "admin:organization:projects:users delete"},
		args: []string{"proj_demo user_demo", "--user-id user_demo proj_demo", "--project-id proj_demo user_demo",
			"--project-id proj_old --project-id proj_demo --user-id user_old --user-id user_demo"},
		plan: `{"dry_run":true,"action":"remove_member","organization_id":"org_target","project":"proj_demo","user_id":"user_demo"}`,
		write: projectSetupStep{"DELETE", "/organization/projects/proj_demo/users/user_demo", "", 200,
			`{"id":"user_demo","object":"organization.project.user.deleted","deleted":true,"extra":"kept"}`},
	},
}

func TestMainProjectRemovalPreviewRoutes(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_PROJECT_ID=proj_context"}
	for _, tc := range projectRemovalCases {
		for _, route := range tc.routes {
			for _, ids := range tc.args {
				t.Run(route+" "+ids, func(t *testing.T) {
					args := []string{"openai", "--format", "json", "--organization", "org_default", "--header", "OpenAI-Organization: org_target"}
					args = append(args, strings.Fields(route+" "+ids+" --dry-run")...)
					got := runMainDispatchWithEnv(t, "bash", env, args...)
					require.Zero(t, got.code, got.stderr)
					require.Empty(t, got.stderr)
					require.JSONEq(t, tc.plan, got.stdout)
				})
			}
		}
	}
	for _, example := range []string{
		"admin projects archive --project-id proj_demo --dry-run",
		"admin projects users delete --project-id proj_demo --user-id user_demo --dry-run",
	} {
		command, _, _ := strings.Cut(example, " --")
		help := runMainDispatch(t, "bash", append(strings.Fields("openai "+command), "--help")...)
		require.Zero(t, help.code, help.stderr)
		require.Contains(t, strings.Join(strings.Fields(help.stdout), " "), "openai "+example)
		got := runMainDispatch(t, "bash", strings.Fields("openai "+example)...)
		require.Zero(t, got.code, got.stderr)
		require.Contains(t, got.stdout, "Preview only. No API requests.")
		require.Contains(t, got.stdout, "proj_demo")
		if strings.Contains(command, "archive") {
			require.Contains(t, got.stdout, "cannot undo")
		} else {
			require.Contains(t, got.stdout, "user_demo")
			require.Contains(t, got.stdout, "access through groups")
		}
	}
}

func TestMainProjectRemovalPreviewInputs(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	for _, tc := range []struct{ command, input, want string }{
		{"projects archive", `{"project_id":"proj_pipe"}`, `{"dry_run":true,"action":"archive","project":"proj_pipe"}`},
		{"projects users delete proj_arg", "project_id: proj_pipe\nuser_id: user_pipe", `{"dry_run":true,"action":"remove_member","project":"proj_arg","user_id":"user_pipe"}`},
		{"projects users delete --project-id proj_flag user_arg --transform user_id", `{"project_id":"proj_pipe","user_id":"user_pipe"}`, `"user_arg"`},
		{"projects users delete", `{"project_id":"proj_pipe","user_id":null}`, ""},
	} {
		t.Run(tc.command, func(t *testing.T) {
			in, err := os.CreateTemp(t.TempDir(), "stdin")
			require.NoError(t, err)
			defer in.Close()
			_, err = in.WriteString(tc.input)
			require.NoError(t, err)
			_, err = in.Seek(0, 0)
			require.NoError(t, err)
			args := strings.Fields("openai " + tc.command + " --dry-run --format jsonl")
			got := runMainDispatchWithStdin(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL}, in, args...)
			if tc.want == "" {
				require.Equal(t, 3, got.code, got.stderr)
				require.Empty(t, got.stdout)
				return
			}
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, tc.want, got.stdout)
		})
	}
}

func TestMainProjectRemovalPreviewInvalidTargets(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	const private = "syntheticPrivateMarker"
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_CUSTOM_HEADERS=X-API-Key: " + private}
	for _, command := range []string{
		"projects archive", "projects users delete proj_demo", "projects archive proj_demo extra",
		"projects archive ../other", "projects users delete proj_demo /other", "projects archive sk-example",
		"projects archive proj_" + private, "projects users delete proj_demo user_" + private,
		"projects users delete proj_demo user_demo extra", "projects archive proj_demo --format explore",
	} {
		t.Run(command, func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+command+" --dry-run")...)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.NotEmpty(t, got.stderr)
			require.NotContains(t, got.stderr, private)
		})
	}
}

func TestMainProjectRemovalRejectsConsumedDryRun(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}
	for _, tc := range projectRemovalCases {
		for _, route := range tc.routes {
			flags := tc.args[len(tc.args)-1]
			cases := []string{
				route + " --project-id --dry-run " + flags,
				"--organization --dry-run=true " + route + " " + flags,
				route + " " + flags + " --organization -dry-run=1",
				route + " --project-id --dry-run " + flags + " --dry-run=false",
			}
			if tc.write.method == "DELETE" {
				cases = append(cases, route+" --user-id --dry-run "+flags)
			}
			for _, command := range cases {
				t.Run(command, func(t *testing.T) {
					got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+command)...)
					require.Equal(t, 3, got.code, got.stderr)
					require.Empty(t, got.stdout)
					require.Contains(t, got.stderr, "--dry-run")
					require.NotContains(t, got.stderr, setupAdminKey)
				})
			}
		}
	}
}

func TestMainProjectRemovalStillApplies(t *testing.T) {
	for _, tc := range projectRemovalCases {
		for _, route := range tc.routes {
			for i, ids := range tc.args {
				t.Run(route+" "+ids, func(t *testing.T) {
					server := projectSetupServer(t, []projectSetupStep{tc.write}, "Bearer "+setupAdminKey)
					env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}
					args := strings.Fields("openai --format json " + route + " " + ids)
					if i == 0 {
						args = append(args, "--dry-run=false")
					}
					got := runMainDispatchWithEnv(t, "bash", env, args...)
					require.Zero(t, got.code, got.stderr)
					require.Empty(t, got.stderr)
					require.JSONEq(t, tc.write.response, got.stdout)
				})
			}
		}
	}
}
