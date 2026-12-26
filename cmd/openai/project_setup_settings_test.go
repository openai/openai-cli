package main

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainProjectSetupAppliesAndVerifiesSettingsBeforeGrant(t *testing.T) {
	const base = "/organization/projects/proj_created/"
	const spend = `{"currency":"USD","interval":"month","threshold_amount":2500}`
	const spendRead = `{"object":"project.spend_limit","currency":"USD","interval":"month","threshold_amount":2500}`
	const models = `{"mode":"allow_list","model_ids":["model.a","model:b"]}`
	const modelRead = `{"object":"project.model_permissions","mode":"allow_list","model_ids":["model:b","model.a"]}`
	const tools = `{"mcp":{"enabled":true},"web_search":{"enabled":false}}`
	steps := []projectSetupStep{projectSetupSteps()[0],
		{"POST", base + "spend_limit", spend, 200, spendRead}, {"GET", base + "spend_limit", "", 200, spendRead},
		{"POST", base + "model_permissions", models, 200, modelRead}, {"GET", base + "model_permissions", "", 200, modelRead},
		{"POST", base + "hosted_tool_permissions", tools, 200, tools}, {"GET", base + "hosted_tool_permissions", "", 200, tools}}
	steps = append(steps, projectSetupSteps()[1:]...)
	got := runProjectSetup(t, projectSetupServer(t, steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey, "--name", "Demo", "--email", "alex@example.test", "--monthly-spend-limit-cents", "2500", "--model-permission-mode", "allow_list", "--model-id", "model:b", "--model-id", "model.a", "--enable-tool", "mcp", "--disable-tool", "web_search", "--yes", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	var receipt struct {
		Settings json.RawMessage `json:"settings"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
	require.JSONEq(t, `{"monthly_spend_limit_cents":2500,"model_permission_mode":"allow_list","model_ids":["model.a","model:b"],"hosted_tools":{"mcp":true,"web_search":false}}`, string(receipt.Settings))
}

func TestMainProjectSetupResumesSettingsWithoutDuplicateWrites(t *testing.T) {
	const project = "/organization/projects/proj_created"
	const spend = `{"currency":"USD","interval":"month","threshold_amount":100}`
	const current = `{"object":"project.spend_limit","currency":"USD","interval":"month","threshold_amount":100}`
	for _, tc := range []struct {
		name    string
		reads   []projectSetupStep
		success bool
	}{
		{"already_applied", []projectSetupStep{{"GET", project + "/spend_limit", "", 200, current}}, true},
		{"missing", []projectSetupStep{{"GET", project + "/spend_limit", "", 404, `{}`}, {"POST", project + "/spend_limit", spend, 200, current}, {"GET", project + "/spend_limit", "", 200, current}}, true},
		{"verification_mismatch", []projectSetupStep{{"GET", project + "/spend_limit", "", 404, `{}`}, {"POST", project + "/spend_limit", spend, 200, current}, {"GET", project + "/spend_limit", "", 200, `{"threshold_amount":100}`}}, false},
		{"read_forbidden", []projectSetupStep{{"GET", project + "/spend_limit", "", 403, `{}`}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := append([]projectSetupStep{{"GET", project, "", 200, setupProject}}, tc.reads...)
			args := []string{"--project-id", "proj_created", "--monthly-spend-limit-cents", "100", "--yes", "--format", "json"}
			if !tc.success {
				args = append(args, "--email", "alex@example.test")
			}
			got := runProjectSetup(t, projectSetupServer(t, steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey, args...)
			if tc.success {
				require.Zero(t, got.code, "%+v", got)
				require.Contains(t, got.stdout, "monthly_spend_limit_cents")
			} else {
				require.NotZero(t, got.code)
				require.Contains(t, got.stderr, "--project-id proj_created")
			}
		})
	}
}

func TestMainProjectSetupValidatesAndPreviewsSettingsOffline(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	for _, args := range [][]string{
		{"--monthly-spend-limit-cents", "0"}, {"--model-id", "foo"}, {"--model-permission-mode", "allow_list"}, {"--model-permission-mode", "invalid", "--model-id", "foo"},
		{"--enable-tool", "invented"}, {"--enable-tool", "mcp", "--disable-tool", "mcp"},
	} {
		got := runProjectSetup(t, server, t.TempDir(), "", append([]string{"--name", "Demo", "--dry-run"}, args...)...)
		require.Equal(t, 3, got.code, "%+v", got)
	}
	got := runProjectSetup(t, server, t.TempDir(), "", "--name", "Demo", "--monthly-spend-limit-cents", "100", "--disable-tool", "mcp", "--format", "json", "--dry-run")
	require.Zero(t, got.code, "%+v", got)
	require.Contains(t, got.stdout, "USD cents")
	require.Contains(t, got.stdout, "Hosted tool mcp enabled: false")
}

func TestMainProjectSetupRejectsImplicitOctalLimitBeforeRequests(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	for _, args := range [][]string{
		{"--name", "Demo", "--monthly-spend-limit-cents", "01000", "--dry-run"},
		{"--name", "Demo", "--monthly-spend-limit-cents=01000", "--email", "alex@example.test", "--yes"},
		{"--project-id", "proj_created", "--monthly-spend-limit-cents", "+0_1000", "--yes"},
	} {
		got := runProjectSetup(t, server, t.TempDir(), setupAdminKey, args...)
		require.Equal(t, 3, got.code, "%+v", got)
		require.Contains(t, got.stderr, "without leading zeros")
		require.Empty(t, got.stdout)
	}
	got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=" + setupAdminKey, "OPENAI_BASE_URL=" + server.URL},
		"openai", "org", "projects", "bootstrap", "--name", "Demo", "--monthly-spend-limit-cents", "01000", "--yes")
	require.Equal(t, 3, got.code, "%+v", got)
	require.Contains(t, got.stderr, "without leading zeros")
}

func TestMainProjectSetupExplicitSpendLimits(t *testing.T) {
	const path = "/organization/projects/proj_created/spend_limit"
	for _, tc := range []struct{ input, cents string }{
		{"1000", "1000"}, {"+1_000", "1000"}, {"0o1000", "512"}, {"0x200", "512"}, {"0b1000", "8"}, {"0007", "7"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			fields := `"currency":"USD","interval":"month","threshold_amount":` + tc.cents
			read := `{"object":"project.spend_limit",` + fields + `}`
			steps := []projectSetupStep{projectSetupSteps()[0],
				{"POST", path, "{" + fields + "}", 200, read},
				{"GET", path, "", 200, read}}
			got := runProjectSetup(t, projectSetupServer(t, steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey,
				"--name", "Demo", "--monthly-spend-limit-cents", tc.input, "--yes", "--format", "json")
			require.Zero(t, got.code, "%+v", got)
			var receipt struct{ Settings json.RawMessage }
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
			require.JSONEq(t, `{"monthly_spend_limit_cents":`+tc.cents+"}", string(receipt.Settings))
		})
	}
}
