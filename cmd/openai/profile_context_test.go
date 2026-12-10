package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func profileProcessEnvironment(home string) []string {
	return []string{"HOME=" + home, "USERPROFILE=" + home, "APPDATA=" + home,
		"XDG_CONFIG_HOME=" + home, "LOCALAPPDATA=" + home, "OPENAI_PICKER_SHELL=off",
		"HTTP_PROXY=", "HTTPS_PROXY=", "ALL_PROXY=", "NO_PROXY=127.0.0.1,localhost"}
}

func TestMainDispatchIsolatesAmbientProfiles(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(key, home)
	}
	env := profileProcessEnvironment(home)
	create := runMainDispatchWithEnv(t, "bash", env, "openai", "profile", "create", "ambient")
	require.Zero(t, create.code, create.stderr)
	list := runMainDispatch(t, "bash", "openai", "profile", "list", "--format=json")
	require.Zero(t, list.code, list.stderr)
	require.JSONEq(t, "[]", list.stdout)
	explicit := runMainDispatchWithEnv(t, "bash", env, "openai", "profile", "get", "ambient")
	require.Zero(t, explicit.code, explicit.stderr)
}

func TestMainProfileContextReachesRequests(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	env := append(profileProcessEnvironment(t.TempDir()), globalFlagsEnv(server)...)
	run := func(extraEnv, flags []string, command ...string) mainDispatchResult {
		t.Helper()
		args := slices.Concat([]string{"openai"}, flags, command)
		return runMainDispatchWithEnv(t, "bash", slices.Concat(env, extraEnv), args...)
	}
	for _, args := range [][]string{
		{"profile", "create", "work"},
		{"profile", "set", "work", "--organization=org_work", "--project=proj_staging"},
		{"profile", "activate", "work"},
	} {
		got := run(nil, nil, args...)
		require.Zero(t, got.code, "%s", got.stderr)
	}
	for _, selector := range []struct {
		env, flags    []string
		source, value string
	}{
		{nil, nil, "saved default", "work"},
		{[]string{"OPENAI_PROFILE=work"}, nil, "environment:OPENAI_PROFILE", "work"},
		{nil, []string{"--profile=work"}, "flag:--profile", "work"},
		{nil, []string{"--profile="}, "flag:--profile", ""},
	} {
		report := decodeAuthStatus(t, run(selector.env, selector.flags, "auth", "status", "--format=json"))
		require.Equal(t, authStatusValueResult{Value: selector.value, Source: selector.source}, report.Profile)
	}
	const custom = "OPENAI_CUSTOM_HEADERS=OpenAI-Project: proj_custom"
	for _, tc := range []struct {
		name        string
		env, flags  []string
		wantProject string
		wantSource  string
	}{
		{"fresh process", nil, nil, "proj_staging", "profile:work"},
		{"profile beats custom header", []string{custom}, nil, "proj_staging", "profile:work"},
		{"environment", []string{"OPENAI_PROJECT_ID=proj_env"}, nil, "proj_env", "environment:OPENAI_PROJECT_ID"},
		{"one invocation", []string{"OPENAI_PROJECT_ID=proj_env"}, []string{"--project=proj_flag"}, "proj_flag", "flag:--project"},
		{"literal header", nil, []string{"--project=proj_flag", "-H", "OpenAI-Project: proj_header"}, "proj_header", "flag:--header"},
		{"empty explicit project", nil, []string{"--project="}, "", "flag:--project"},
		{"disable profile", []string{custom}, []string{"--profile="}, "proj_custom", "environment:OPENAI_CUSTOM_HEADERS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := decodeAuthStatus(t, run(tc.env, tc.flags, "auth", "status", "--format=json"))
			require.Equal(t, tc.wantProject, report.Project.Value)
			require.Equal(t, tc.wantSource, report.Project.Source)
			require.Empty(t, requests, "local operations contacted the server")
			got := run(tc.env, tc.flags, "models", "list", "--format=raw")
			require.Zero(t, got.code, "%s", got.stderr)
			req := globalFlagsOneRequest(t, requests)
			require.Equal(t, "/models", req.path)
			require.Equal(t, report.Project.Value, req.header.Get("OpenAI-Project"))
			require.Equal(t, report.Organization.Value, req.header.Get("OpenAI-Organization"))
			require.Equal(t, "Bearer synthetic-env-key", req.header.Get("Authorization"))
		})
	}

	got := run([]string{"OPENAI_PROJECT_ID=proj_from_shell"}, nil,
		"profile", "set", "work", "--project=proj_next", "--format=json")
	require.Zero(t, got.code, "%s", got.stderr)
	var receipt struct {
		Profile struct{ Values map[string]string }
	}
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
	require.Equal(t, "proj_next", receipt.Profile.Values["project"])
	require.Equal(t, "proj_from_shell", decodeAuthStatus(t, run([]string{"OPENAI_PROJECT_ID=proj_from_shell"}, nil, "auth", "status", "--format=json")).Project.Value)
	require.Equal(t, "proj_next", decodeAuthStatus(t, run(nil, nil, "auth", "status", "--format=json")).Project.Value)
	got = run(nil, []string{"--profile=missing"}, "models", "list")
	require.NotZero(t, got.code)
	require.Empty(t, requests, "unknown profiles must fail before dispatch")

	denied, attempts := globalFlagsServer(t, `{"error":{"message":"denied","type":"permission_error"}}`, 403)
	got = run([]string{"OPENAI_BASE_URL=" + denied.URL}, []string{"--project=proj_denied"}, "models", "list")
	require.NotZero(t, got.code)
	require.Equal(t, "proj_denied", globalFlagsOneRequest(t, attempts).header.Get("OpenAI-Project"))
	require.Equal(t, "proj_next", decodeAuthStatus(t, run(nil, nil, "auth", "status", "--format=json")).Project.Value)
}

func TestMainProfileSelectsAdminRequestContext(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"object":"list","data":[],"has_more":false}`)
	env := append(profileProcessEnvironment(t.TempDir()), globalFlagsEnv(server, "OPENAI_ADMIN_KEY=synthetic-admin-token")...)
	run := func(args ...string) mainDispatchResult {
		t.Helper()
		return runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
	}
	for _, args := range [][]string{
		{"profile", "create", "support"},
		{"profile", "set", "support", "--organization=org_support", "--project=proj_support"},
	} {
		got := run(args...)
		require.Zero(t, got.code, "%s", got.stderr)
	}
	for _, args := range [][]string{
		{"--profile=support", "admin", "org", "projects", "list", "--format=json"},
		{"admin", "org", "projects", "list", "--profile=support", "--format=json"},
	} {
		got := run(args...)
		require.Zero(t, got.code, "%s", got.stderr)
		req := globalFlagsOneRequest(t, requests)
		require.Equal(t, "/organization/projects", req.path)
		require.Equal(t, "org_support", req.header.Get("OpenAI-Organization"))
		require.Equal(t, "proj_support", req.header.Get("OpenAI-Project"))
		require.Equal(t, "Bearer synthetic-admin-token", req.header.Get("Authorization"))
	}
}

func TestMainProfileHeaderWhitespaceMatchesWire(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	home := t.TempDir()
	env := append(profileProcessEnvironment(home), globalFlagsEnv(server, "OPENAI_CUSTOM_HEADERS=OpenAI-Project: lower_default")...)
	run := func(args ...string) mainDispatchResult {
		t.Helper()
		return runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
	}
	require.Zero(t, run("profile", "create", "work").code)
	require.Zero(t, run("profile", "activate", "work").code)
	check := func(project string) {
		t.Helper()
		report := decodeAuthStatus(t, run("auth", "status", "--format=json"))
		require.Equal(t, authStatusValueResult{Value: project, Source: "profile:work"}, report.Project)
		got := run("models", "list", "--format=raw")
		require.Zero(t, got.code, "%s", got.stderr)
		require.Equal(t, project, globalFlagsOneRequest(t, requests).header.Get("OpenAI-Project"))
	}
	for _, tc := range []struct{ saved, effective string }{
		{"proj_team", "proj_team"}, {"", ""}, {"   ", ""}, {"  proj team/a  ", "proj team/a"},
	} {
		got := run("profile", "set", "work", "--project="+tc.saved, "--format=json")
		require.Zero(t, got.code, "%s", got.stderr)
		var receipt struct {
			Profile struct{ Values map[string]string }
		}
		require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
		require.Equal(t, tc.effective, receipt.Profile.Values["project"])
		check(tc.effective)
	}
	require.NotZero(t, run("profile", "set", "work", "--project=\tproj_bad").code)
	check("proj team/a")
	// Restore an older profile file and verify its effective value in a fresh process.
	path := profileRegistryPath(t, home)
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"default_profile":"work","profiles":{"work":{"project":" proj_old "}}}`), 0600))
	check("proj_old")
}

func profileRegistryPath(t *testing.T, home string) string {
	t.Helper()
	var registry string
	require.NoError(t, filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Name() == "profiles.json" {
			registry = path
		}
		return err
	}))
	require.NotEmpty(t, registry)
	return registry
}

func TestMainProfileContextPreservesMalformedRegistry(t *testing.T) {
	home := t.TempDir()
	env := profileProcessEnvironment(home)
	run := func(args ...string) mainDispatchResult {
		return runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
	}
	got := run("profile", "create", "work")
	require.Zero(t, got.code, "%s", got.stderr)
	registry := profileRegistryPath(t, home)
	const damaged = "{damaged"
	require.NoError(t, os.WriteFile(registry, []byte(damaged), 0600))
	got = run("profile", "set", "work", "--project=proj_other")
	require.NotZero(t, got.code)
	after, err := os.ReadFile(registry)
	require.NoError(t, err)
	require.Equal(t, damaged, string(after))
}

func TestMainProfileRejectsConfiguredCredentialsBeforeDispatch(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	env := append(profileProcessEnvironment(t.TempDir()), globalFlagsEnv(server)...)
	run := func(settings []string, args ...string) mainDispatchResult {
		t.Helper()
		return runMainDispatchWithEnv(t, "bash", slices.Concat(env, settings), append([]string{"openai"}, args...)...)
	}
	const secret = "synthetic-credential-for-profile-test"
	key := []string{"OPENAI_ADMIN_KEY=" + secret + " "}
	require.Zero(t, run(nil, "profile", "create", "team").code)
	require.Zero(t, run(nil, "profile", "activate", "team").code)

	for _, field := range []string{"organization", "project"} {
		t.Run(field, func(t *testing.T) {
			// A profile created before this credential was configured remains inspectable and repairable.
			flag := "--" + field
			got := run(key, "profile", "set", "team", flag+"="+secret)
			require.NotZero(t, got.code)
			require.NotContains(t, got.stdout+got.stderr, secret)
			require.Zero(t, run(nil, "profile", "set", "team", flag+"="+secret).code)
			for _, args := range [][]string{{"auth", "status", "--format=json"}, {"profile", "get", "team"}, {"profile", "list", "--format=jsonl"}} {
				got = run(key, args...)
				require.Zero(t, got.code, "%s", got.stderr)
				require.Contains(t, got.stdout, "[redacted]")
				require.NotContains(t, got.stdout+got.stderr, secret)
			}
			got = run(key, "--debug", "models", "list")
			require.NotZero(t, got.code)
			require.Contains(t, got.stderr, "contains a credential")
			require.NotContains(t, got.stdout+got.stderr, secret)
			for _, args := range [][]string{{"doctor"}, {"doctor", "--network", "--format=json"}} {
				got = run(key, args...)
				require.Equal(t, 1, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "contains a credential")
				require.NotContains(t, got.stderr, secret)
			}
			for _, args := range [][]string{
				{flag + "=", "doctor"},
				{"-H", "OpenAI-" + field + ": explicit_safe", "doctor"},
				{"--profile=", "doctor"},
			} {
				got = run(key, append(args, "--format=json")...)
				require.Zero(t, got.code, "%s", got.stderr)
				require.True(t, json.Valid([]byte(got.stdout)))
				require.NotContains(t, got.stdout+got.stderr, secret)
			}
			require.Empty(t, requests)
			got = run(key, flag+"=explicit_safe", "models", "list", "--format=raw")
			require.Zero(t, got.code, "%s", got.stderr)
			req := globalFlagsOneRequest(t, requests)
			require.Equal(t, "explicit_safe", req.header.Get("OpenAI-"+field))
			require.Equal(t, "Bearer synthetic-env-key", req.header.Get("Authorization"))
			got = run(key, "profile", "set", "team", "--unset="+field)
			require.Zero(t, got.code, "%s", got.stderr)
			require.NotContains(t, got.stdout+got.stderr, secret)
		})
	}
	require.Zero(t, run(nil, "profile", "create", secret).code)
	got := run(key, "profile", "activate", secret)
	require.NotZero(t, got.code)
	require.NotContains(t, got.stdout+got.stderr, secret)
	got = run(key, "profile", "delete", secret)
	require.Zero(t, got.code, "%s", got.stderr)
	require.NotContains(t, got.stdout+got.stderr, secret)
	require.Empty(t, requests)
}

func TestMainProfileRejectsUnconfiguredOpenAIKeys(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	home := t.TempDir()
	env := append(profileProcessEnvironment(home), globalFlagsEnv(server)...)
	run := func(args ...string) mainDispatchResult {
		t.Helper()
		return runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
	}
	const name = "sk-proj-team"
	require.Zero(t, run("profile", "create", name).code)
	require.Zero(t, run("profile", "set", name, "--project=sk-admin-tools").code)
	path := profileRegistryPath(t, home)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	// Construct fake credentials locally, separately from any configured credential.
	material := strings.Repeat("F", 20) + "T3BlbkFJ" + strings.Repeat("X", 20)
	for _, prefix := range []string{"sk-proj-", "sk-admin-", "sk-svcacct-", "sk-"} {
		key := prefix + material
		for _, args := range [][]string{{"profile", "create", key}, {"profile", "set", name, "--project=" + key},
			{"profile", "set", name, "--organization=" + key}} {
			got := run(args...)
			require.NotZero(t, got.code)
			require.NotContains(t, got.stdout+got.stderr, key)
		}
	}
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
	// An earlier CLI could store a key in either a field or the profile name.
	projectKey, profileKey := "sk-proj-"+material, "sk-admin-"+material
	legacy := `{"version":1,"default_profile":"` + profileKey + `","profiles":{"` + profileKey + `":{"project":"` + projectKey + `"}}}`
	require.NoError(t, os.WriteFile(path, []byte(legacy), 0600))
	for _, args := range [][]string{{"auth", "status"}, {"auth", "status", "--format=json"}, {"profile", "list", "--format=jsonl"}, {"profile", "get", profileKey}} {
		got := run(args...)
		require.Zero(t, got.code, "%s", got.stderr)
		require.Contains(t, got.stdout, "[redacted]")
		require.NotContains(t, got.stdout+got.stderr, projectKey)
		require.NotContains(t, got.stdout+got.stderr, profileKey)
	}
	got := run("--debug", "models", "list")
	require.NotZero(t, got.code)
	require.NotContains(t, got.stdout+got.stderr, projectKey)
	require.NotContains(t, got.stdout+got.stderr, profileKey)
	require.Empty(t, requests)
	got = run("profile", "set", profileKey, "--unset=project")
	require.Zero(t, got.code, "%s", got.stderr)
	require.NotContains(t, got.stdout+got.stderr, profileKey)
	got = run("profile", "delete", profileKey, "--deactivate")
	require.Zero(t, got.code, "%s", got.stderr)
	require.NotContains(t, got.stdout+got.stderr, profileKey)
	after, err = os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(after), projectKey)
	require.NotContains(t, string(after), profileKey)
}
