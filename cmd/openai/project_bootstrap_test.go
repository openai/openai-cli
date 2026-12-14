package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainProjectBootstrapRateLimitVerification(t *testing.T) {
	const path = "/organization/projects/proj_created/rate_limits"
	const before = `{"id":"rl_1","object":"project.rate_limit","model":"model.one","max_requests_per_1_minute":10,"max_tokens_per_1_minute":200}`
	const after = `{"id":"rl_1","object":"project.rate_limit","model":"model.one","max_requests_per_1_minute":25,"max_tokens_per_1_minute":200}`
	page := func(rows string) string { return `{"data":[` + rows + `],"has_more":false}` }
	for _, tc := range []struct {
		name    string
		steps   []projectSetupStep
		success bool
	}{
		{"changed", []projectSetupStep{{"GET", path, "", 200, page(before)}, {"POST", path + "/rl_1", `{"max_requests_per_1_minute":25}`, 200, after}, {"GET", path, "", 200, page(after)}}, true},
		{"unchanged", []projectSetupStep{{"GET", path, "", 200, page(after)}}, true},
		{"replaced_id", []projectSetupStep{{"GET", path, "", 200, page(before)}, {"POST", path + "/rl_1", `{"max_requests_per_1_minute":25}`, 200, after}, {"GET", path, "", 200, page(strings.ReplaceAll(after, "rl_1", "rl_2"))}}, false},
		{"duplicate_id", []projectSetupStep{{"GET", path, "", 200, page(before + "," + strings.ReplaceAll(before, "model.one", "model.two"))}}, false},
		{"missing_field", []projectSetupStep{{"GET", path, "", 200, page(strings.ReplaceAll(before, `"max_requests_per_1_minute":10`, `"max_requests_per_1_minute":null`))}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := append([]projectSetupStep{{"GET", "/organization/projects/proj_created", "", 200, setupProject}}, tc.steps...)
			server := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
			env := []string{"OPENAI_ADMIN_KEY=" + setupAdminKey, "OPENAI_BASE_URL=" + server.URL}
			args := []string{"openai", "org", "projects", "bootstrap", "--project-id", "proj_created", "--rate-limit", "model.one:max_requests_per_1_minute=25", "--rate-limit", "model.one:max_tokens_per_1_minute=200", "--yes", "--format", "json"}
			if !tc.success {
				args = append(args, "--email", "alex@example.test", "--invite", "--group-id", "group_one", "--group-role-id", "role_one")
			}
			got := runMainDispatchWithEnv(t, "bash", env, args...)
			if !tc.success {
				require.NotZero(t, got.code)
				require.Contains(t, got.stderr, "--project-id proj_created")
				return
			}
			require.Zero(t, got.code, "%+v", got)
			var result struct {
				Verification []string
				Settings     json.RawMessage
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &result))
			require.JSONEq(t, `{"rate_limits":{"model.one":{"max_requests_per_1_minute":25,"max_tokens_per_1_minute":200}}}`, string(result.Settings))
			require.Equal(t, []string{"Run: openai projects retrieve --project-id proj_created", "Run: openai projects rate-limits list --project-id proj_created"}, result.Verification)
		})
	}
}

func TestMainProjectSetupRateLimitHelp(t *testing.T) {
	const args = "help --all projects rate-limits update"
	const hint = "run the same executable with " + args
	setup := runMainDispatchWithEnv(t, "bash", nil, "openai", "projects", "setup", "--help")
	require.Zero(t, setup.code)
	require.Contains(t, strings.Join(strings.Fields(setup.stdout), " "), hint)
	invalid := runMainDispatchWithEnv(t, "bash", nil, "openai", "projects", "setup", "--name", "Demo",
		"--rate-limit", "model.one:unknown=1", "--dry-run")
	require.Equal(t, 3, invalid.code)
	require.Contains(t, strings.Join(strings.Fields(invalid.stderr), " "), hint)
	update := runMainDispatchWithEnv(t, "bash", nil, append([]string{"openai"}, strings.Fields(args)...)...)
	require.Zero(t, update.code)
	require.Contains(t, update.stdout, "--max-tokens-per-1-day")
	require.Contains(t, update.stdout, "--batch-1-day-max-input-tokens")
}

func TestMainProjectBootstrapDailyTokens(t *testing.T) {
	const path = "/organization/projects/proj_created/rate_limits"
	const row = `{"id":"rl-one","object":"project.rate_limit","model":"model.one","batch_1_day_max_input_tokens":80`
	const before = row + `,"max_tokens_per_1_day":50}`
	const after = row + `,"max_tokens_per_1_day":0}`
	list := func(record string) projectSetupStep {
		return projectSetupStep{"GET", path, "", 200, `{"data":[` + record + `],"has_more":false}`}
	}
	update := projectSetupStep{"POST", path + "/rl-one", `{"max_tokens_per_1_day":0}`, 200, after}
	updateError := update
	updateError.response = row + `,"max_tokens_per_1_day":0,"error":{"message":"denied"}}`
	const readFailure = "Could not read all project rate limits"
	t.Run("new_project", func(t *testing.T) {
		steps := []projectSetupStep{
			{"POST", "/organization/projects", `{"name":"Demo"}`, 201, setupProject},
			list(before), update, list(after),
		}
		got := runProjectSetup(t, projectSetupServer(t, steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey,
			"--name", "Demo", "--rate-limit", "model.one:max_tokens_per_1_day=0",
			"--rate-limit", "model.one:batch_1_day_max_input_tokens=80", "--yes", "--format", "json")
		require.Zero(t, got.code, "%+v", got)
	})
	for _, tc := range []struct {
		name      string
		steps     []projectSetupStep
		wantError string
	}{
		{"set_zero", []projectSetupStep{list(before), update, list(after)}, ""},
		{"already_zero", []projectSetupStep{list(after)}, ""},
		{"batch_only", []projectSetupStep{list(row + "}")}, "did not report a numeric value"},
		{"null", []projectSetupStep{list(row + `,"max_tokens_per_1_day":null}`)}, "did not report a numeric value"},
		{"partial_page", []projectSetupStep{{"GET", path, "", 206, list(before).response}}, readFailure},
		{"numeric_pagination", []projectSetupStep{{"GET", path, "", 200, `{"data":[` + before + `],"has_more":0}`}}, readFailure},
		{"wrong_project", []projectSetupStep{list(row + `,"max_tokens_per_1_day":50,"project_id":"other"}`)}, "incomplete rate-limit record"},
		{"duplicate_limit", []projectSetupStep{list(row + `,"max_tokens_per_1_day":50,"max_tokens_per_1_day":null}`)}, readFailure},
		{"update_error", []projectSetupStep{list(before), updateError}, "Could not confirm the model rate-limit update"},
		{"trailing_data", []projectSetupStep{list(before), update, {"GET", path, "", 200, list(after).response + `{}`}}, readFailure},
		{"partial_verification", []projectSetupStep{list(before), update, {"GET", path, "", 206, list(after).response}}, readFailure},
		{"failed_verification", []projectSetupStep{list(before), update, list(before)}, "Could not verify the model rate limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := append([]projectSetupStep{{"GET", "/organization/projects/proj_created", "", 200, setupProject}}, tc.steps...)
			server := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
			args := []string{"--project-id", "proj_created", "--rate-limit", "model.one:max_tokens_per_1_day=0", "--yes", "--format", "json"}
			if tc.wantError != "" {
				args = append(args, "--email", "alex@example.test")
			}
			got := runProjectSetup(t, server, t.TempDir(), setupAdminKey, args...)
			if tc.wantError != "" {
				require.NotZero(t, got.code)
				require.Contains(t, got.stderr, tc.wantError)
				require.Contains(t, got.stderr, "--project-id proj_created")
				return
			}
			require.Zero(t, got.code, "%+v", got)
			var result struct{ Settings json.RawMessage }
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &result))
			require.JSONEq(t, `{"rate_limits":{"model.one":{"max_tokens_per_1_day":0}}}`, string(result.Settings))
		})
	}
}

func TestMainProjectSetupRejectsAmbiguousRateLimitTarget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"partial", 206, setupProject},
		{"embedded_error", 200, strings.Replace(setupProject, "}", `,"error":{"message":"denied"}}`, 1)},
		{"duplicate_id", 200, strings.Replace(setupProject, "}", `,"id":"other"}`, 1)},
		{"trailing_data", 200, setupProject + `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []projectSetupStep{{"GET", setupExistingProject, "", tc.status, tc.body}}
			got := runProjectSetup(t, projectSetupServer(t, steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey,
				"--project-id", "proj_created", "--rate-limit", "model.one:max_tokens_per_1_day=0", "--yes")
			require.NotZero(t, got.code)
			require.Contains(t, got.stderr, "Could not confirm the target project")
		})
	}
}

func TestMainProjectSetupVerificationCommandsExist(t *testing.T) {
	for _, cmd := range []string{"org projects bootstrap", "projects retrieve", "admin projects spend-limit retrieve", "admin projects model-permissions retrieve", "admin projects hosted-tool-permissions retrieve", "projects rate-limits list", "admin projects users retrieve", "admin invites retrieve", "org access explain"} {
		args := append([]string{"openai"}, strings.Fields(cmd)...)
		got := runMainDispatchWithEnv(t, "bash", nil, append(args, "--help")...)
		require.Zero(t, got.code, "%s: %+v", cmd, got)
	}
}

func TestMainProjectBootstrapRequiresCreatedProjectIdentity(t *testing.T) {
	for _, reply := range []string{strings.Replace(setupProject, `,"name":"Demo"`, "", 1), strings.Replace(setupProject, "Demo", "Other", 1)} {
		srv := projectSetupServer(t, []projectSetupStep{{"POST", "/organization/projects", `{"name":"Demo"}`, 200, reply}}, "Bearer "+setupAdminKey)
		got := runProjectSetup(t, srv, t.TempDir(), setupAdminKey, "--name", "Demo", "--monthly-spend-limit-cents", "250", "--yes")
		require.NotZero(t, got.code)
		require.Contains(t, got.stderr, "Could not confirm the target project")
	}
}
