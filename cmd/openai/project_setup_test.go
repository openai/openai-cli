package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	setupProject   = `{"id":"proj_created","object":"organization.project","name":"Demo","created_at":1700000000,"status":"active"}`
	setupMember    = `{"id":"user_added","object":"organization.project.user","email":"alex@example.test","name":"Alex","role":"member","added_at":1700000000}`
	setupAdminKey  = "sk-fake-project-setup-admin"
	setupMemberKey = "sk-fake-project-setup-member"
)

type projectSetupStep struct {
	method, path string
	payload      string
	status       int
	response     string
}

// Each request consumes exactly one step. Unexpected calls, including retries, fail the test.
func projectSetupServer(t *testing.T, steps []projectSetupStep, authorization string) *httptest.Server {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := int(requests.Add(1)) - 1
		if index >= len(steps) {
			t.Errorf("unexpected request %d: %s %s", index+1, r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step := steps[index]
		assert.Equal(t, step.method, r.Method)
		path, query, checkQuery := strings.Cut(step.path, "?")
		assert.Equal(t, path, r.URL.Path)
		if checkQuery {
			want, err := url.ParseQuery(query)
			assert.NoError(t, err)
			assert.Equal(t, want, r.URL.Query())
		}
		assert.Equal(t, authorization, r.Header.Get("Authorization"))
		data, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		if step.payload != "" {
			assert.JSONEq(t, step.payload, string(data))
		} else {
			assert.Empty(t, data)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(step.status)
		_, _ = io.WriteString(w, step.response)
	}))
	t.Cleanup(func() {
		server.Close()
		require.Equal(t, len(steps), int(requests.Load()), "expected one call per step")
	})
	return server
}

func projectSetupSteps() []projectSetupStep {
	return []projectSetupStep{
		{http.MethodPost, "/organization/projects", `{"name":"Demo"}`, http.StatusOK, setupProject},
		{http.MethodPost, "/organization/projects/proj_created/users", `{"email":"alex@example.test","role":"member"}`, http.StatusOK, setupMember},
		{http.MethodGet, "/organization/projects/proj_created/users/user_added", "", http.StatusOK, setupMember},
	}
}

func runProjectSetup(t *testing.T, server *httptest.Server, home string, adminKey string, args ...string) mainDispatchResult {
	t.Helper()
	env := []string{
		"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + home, "FORCE_COLOR=0",
		"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=" + setupMemberKey, "OPENAI_ADMIN_KEY=" + adminKey,
	}
	got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "projects", "setup"}, args...)...)
	require.NotContains(t, got.stdout+got.stderr, setupAdminKey)
	require.NotContains(t, got.stdout+got.stderr, setupMemberKey)
	return got
}

func TestMainProjectSetupFromFlags(t *testing.T) {
	server := projectSetupServer(t, projectSetupSteps(), "Bearer "+setupAdminKey)
	home := t.TempDir()
	got := runProjectSetup(t, server, home, setupAdminKey,
		"--name", "Demo", "--email", "alex@example.test", "--yes", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	var receipt map[string]any
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
	require.Equal(t, "proj_created", receipt["project_id"])
	require.Equal(t, "user_added", receipt["user_id"])
	require.Equal(t, "member", receipt["role"])
	require.Equal(t, "alex@example.test", receipt["email"])

	require.NoError(t, filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		contents, err := os.ReadFile(path)
		if err == nil {
			require.NotContains(t, string(contents), setupAdminKey, "persisted admin key")
			require.NotContains(t, string(contents), setupMemberKey, "persisted project key")
		}
		return err
	}))
}

func TestMainProjectSetupVerifiesOwnerWithRedactedEmail(t *testing.T) {
	steps := projectSetupSteps()
	steps[1].payload = `{"email":"alex@example.test","role":"owner"}`
	// The API marks email and name nullable. The returned user ID identifies the membership.
	const response = `{"id":"user_added","object":"organization.project.user","email":null,"name":null,"role":"owner","added_at":1700000000}`
	steps[1].response = response
	steps[2].response = response
	server := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
	got := runProjectSetup(t, server, t.TempDir(), setupAdminKey,
		"--name", "Demo", "--email", "alex@example.test", "--role", "owner", "--yes", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	var receipt map[string]any
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
	require.Equal(t, "user_added", receipt["user_id"])
	require.Equal(t, "owner", receipt["role"])
}

func TestMainProjectSetupBeforeRequests(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"no confirmation", []string{"--name", "Demo", "--email", "alex@example.test"}},
		{"missing teammate", []string{"--name", "Demo", "--yes"}},
		{"invalid role", []string{"--name", "Demo", "--email", "alex@example.test", "--role", "admin", "--yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := projectSetupServer(t, nil, "")
			got := runProjectSetup(t, server, t.TempDir(), setupAdminKey, tc.flags...)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.NotEmpty(t, got.stderr)
		})
	}
}

func TestMainProjectSetupPreviewsEffectiveOrganization(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   []string
		flags []string
		want  string
	}{
		{name: "credential default"},
		{name: "organization environment", env: []string{"OPENAI_ORG_ID=org_env"}, want: "org_env"},
		{name: "SDK environment headers", env: []string{"OPENAI_CUSTOM_HEADERS=OpenAI-Organization: first\n openai-organization : org_custom "}, want: "org_custom"},
		{name: "organization environment reapplied", env: []string{"OPENAI_CUSTOM_HEADERS=OpenAI-Organization: org_custom", "OPENAI_ORG_ID=org_env"}, want: "org_env"},
		{name: "explicit organization", env: []string{"OPENAI_CUSTOM_HEADERS=OpenAI-Organization: org_custom"}, flags: []string{"--organization", "org_flag"}, want: "org_flag"},
		{name: "explicit header", flags: []string{"--header", "OpenAI-Organization: org_header"}, want: "org_header"},
		{name: "explicit headers override all", env: []string{"OPENAI_ORG_ID=org_env", "OPENAI_CUSTOM_HEADERS=OpenAI-Organization: org_custom"}, flags: []string{"--organization", "org_flag", "-H", "OPENAI-ORGANIZATION: first", "-H", "openai-organization: org_header"}, want: "org_header"},
		{name: "empty flag overrides SDK environment", env: []string{"OPENAI_CUSTOM_HEADERS=OpenAI-Organization: org_custom"}, flags: []string{"--organization="}},
		{name: "empty header clears organization", flags: []string{"--organization", "org_flag", "--header", "OpenAI-Organization:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, tc.want, r.Header.Get("OpenAI-Organization"))
				w.WriteHeader(http.StatusForbidden)
			}))
			defer server.Close()
			env := append([]string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}, tc.env...)
			args := append([]string{"openai", "projects", "setup", "--name", "Demo", "--email", "alex@example.test", "--format", "json"}, tc.flags...)
			preview := runMainDispatchWithEnv(t, "bash", env, append(args, "--dry-run")...)
			require.Zero(t, preview.code, "%+v", preview)
			require.Zero(t, requests.Load())
			var receipt struct{ Steps []string }
			require.NoError(t, json.Unmarshal([]byte(preview.stdout), &receipt))
			require.NotEmpty(t, receipt.Steps)
			want := tc.want
			if want == "" {
				want = "selected by the Admin credential"
			}
			assert.Equal(t, "Organization: "+want, receipt.Steps[0])
			write := runMainDispatchWithEnv(t, "bash", env, append(args, "--yes")...)
			require.NotZero(t, write.code)
			require.Equal(t, int32(1), requests.Load())
		})
	}
}

func TestMainProjectSetupRejectsCredentialInOrganization(t *testing.T) {
	for _, tc := range []struct {
		name, secret string
		env, flags   []string
	}{
		{"API key prefix", "sk-synthetic-mistaken-key", nil, []string{"--header", "OpenAI-Organization: sk-synthetic-mistaken-key"}},
		{"authentication header", "synthetic-token", []string{"OPENAI_CUSTOM_HEADERS=Authorization: Bearer synthetic-token\nOpenAI-Organization: org_synthetic-token"}, nil},
		{"Admin key", setupAdminKey, []string{"OPENAI_ORG_ID=" + setupAdminKey}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := projectSetupServer(t, nil, "")
			env := append([]string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}, tc.env...)
			args := append([]string{"openai", "projects", "setup", "--name", "Demo", "--email", "alex@example.test"}, tc.flags...)
			for _, mode := range []string{"--dry-run", "--yes"} {
				got := runMainDispatchWithEnv(t, "bash", env, append(args, mode)...)
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
				require.NotContains(t, got.stderr, tc.secret)
				require.Contains(t, got.stderr, "organization ID")
			}
		})
	}
}

func TestMainProjectSetupPipedYesDoesNotConfirm(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	input := shellFileInput(t, []byte("y\n"))
	got := runMainDispatchWithStdin(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}, input,
		"openai", "projects", "setup", "--name", "Demo", "--email", "alex@example.test")
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "--yes")
}

func TestMainProjectSetupRequiresAdminCredential(t *testing.T) {
	const ordinary = "OPENAI_API_KEY=" + setupMemberKey
	t.Run("standard service rejects before networking", func(t *testing.T) {
		proxy := projectSetupServer(t, nil, "")
		got := runMainDispatchWithEnv(t, "bash", adminCredentialsProxyEnv(proxy.URL, []string{ordinary}),
			"openai", "--base-url", "https://api.openai.com/v1", "projects", "setup",
			"--name", "Demo", "--email", "alex@example.test", "--yes")
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
		require.Contains(t, got.stderr, "Admin API key required")
		require.NotContains(t, got.stderr, setupMemberKey)
	})
	t.Run("custom service never receives the ordinary key", func(t *testing.T) {
		steps := projectSetupSteps()[:1]
		steps[0].status = http.StatusUnauthorized
		steps[0].response = `{"error":{"message":"test admin credential required"}}`
		server := projectSetupServer(t, steps, "")
		got := runProjectSetup(t, server, t.TempDir(), "",
			"--name", "Demo", "--email", "alex@example.test", "--yes")
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
	})
}

func TestMainProjectSetupRejectsRedirect(t *testing.T) {
	destination := projectSetupServer(t, nil, "")
	var requests atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Location", destination.URL+"/retry-create")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTemporaryRedirect)
		_, _ = io.WriteString(w, setupProject)
	}))
	defer origin.Close()
	got := runProjectSetup(t, origin, t.TempDir(), setupAdminKey, "--name", "Demo", "--email", "alex@example.test", "--yes")
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.EqualValues(t, 1, requests.Load(), "a redirect cannot supply a successful project ID or trigger another write")
}

func TestMainProjectSetupPartialFailure(t *testing.T) {
	const serverError = `{"error":{"message":"synthetic failure","type":"server_error"}}`
	for _, tc := range []struct {
		name                 string
		stage                int
		status               int
		response, expectedID string
	}{
		{"create returned retryable failure", 0, http.StatusServiceUnavailable, serverError, ""},
		{"add returned retryable failure", 1, http.StatusServiceUnavailable, serverError, "proj_created"},
		{"verification forbidden", 2, http.StatusForbidden, serverError, "proj_created"},
		{"verification returned another member", 2, http.StatusOK, strings.Replace(setupMember, "user_added", "user_other", 1), "proj_created"},
		{"verification returned another role", 2, http.StatusOK, strings.Replace(setupMember, `"role":"member"`, `"role":"owner"`, 1), "proj_created"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := projectSetupSteps()[:tc.stage+1]
			steps[tc.stage].status = tc.status
			steps[tc.stage].response = tc.response
			server := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
			got := runProjectSetup(t, server, t.TempDir(), setupAdminKey, "--name", "Demo", "--email", "alex@example.test", "--yes", "--format-error", "json")
			require.True(t, json.Valid([]byte(got.stderr)), "expected one JSON error: %s", got.stderr)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.NotEmpty(t, got.stderr)
			if tc.expectedID != "" {
				require.Contains(t, got.stderr, tc.expectedID, "recovery must identify the created project")
			}
		})
	}
}

const (
	setupInvite          = `{"id":"invite_1","email":"alex@example.test","role":"reader","status":"pending","object":"organization.invite","projects":[{"id":"proj_created","role":"member"}]}`
	setupGroup           = `{"group_id":"group_1","project_id":"proj_created","group_name":"Engineering","object":"project.group"}`
	setupGroupRole       = `{"id":"role_1","name":"Member"}`
	setupProjectGroups   = "/organization/projects/proj_created/groups"
	setupRolePath        = "/projects/proj_created/groups/group_1/roles/role_1"
	setupExistingProject = "/organization/projects/proj_created"
)

func TestMainProjectSetupInviteAndGroup(t *testing.T) {
	const euProject = `{"id":"proj_created","name":"Demo","status":"active","object":"organization.project","residency":"EU_STORAGE_PROCESSING"}`
	server := projectSetupServer(t, []projectSetupStep{
		{"POST", "/organization/projects", `{"name":"Demo","residency":"EU_STORAGE_PROCESSING"}`, 200, euProject},
		{"GET", "/projects/proj_created/roles/role_1", "", 200, setupGroupRole},
		{"GET", "/organization/invites", "", 200, `{"data":[],"has_more":false}`},
		{"POST", "/organization/invites", `{"email":"alex@example.test","role":"reader","projects":[{"id":"proj_created","role":"member"}]}`, 200, setupInvite},
		{"GET", "/organization/invites/invite_1", "", 200, setupInvite},
		{"POST", setupProjectGroups, `{"group_id":"group_1","role":"role_1"}`, 200, setupGroup},
		{"GET", setupRolePath, "", 200, setupGroupRole},
	}, "Bearer "+setupAdminKey)
	got := runProjectSetup(t, server, t.TempDir(), setupAdminKey, "--name", "Demo", "--residency", "EU_STORAGE_PROCESSING", "--email", "alex@example.test", "--invite", "--group-id", "group_1", "--group-role-id", "role_1", "--yes", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	var receipt map[string]any
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
	require.Equal(t, "pending", receipt["invite_status"])
	require.Equal(t, "EU_STORAGE_PROCESSING", receipt["residency"])
	require.Equal(t, "role_1", receipt["group_role_id"])
	require.NotContains(t, receipt, "user_id", "a pending invite does not confer access")
}

func TestMainProjectSetupResumeReadsExistingGrants(t *testing.T) {
	server := projectSetupServer(t, []projectSetupStep{
		{"GET", setupExistingProject, "", 200, setupProject},
		{"GET", "/projects/proj_created/roles/role_1", "", 200, setupGroupRole},
		{"GET", "/organization/invites", "", 200, `{"data":[{"id":"other","status":"expired"}],"has_more":true,"last_id":"other"}`},
		{"GET", "/organization/invites", "", 200, `{"data":[` + setupInvite + `],"has_more":false}`},
		{"GET", "/organization/invites/invite_1", "", 200, setupInvite},
		{"GET", setupProjectGroups + "/group_1", "", 200, setupGroup},
		{"GET", setupRolePath, "", 200, setupGroupRole},
	}, "Bearer "+setupAdminKey)
	got := runProjectSetup(t, server, t.TempDir(), setupAdminKey, "--project-id", "proj_created", "--email", "alex@example.test", "--invite", "--group-id", "group_1", "--group-role-id", "role_1", "--yes", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	require.Contains(t, got.stdout, `"invite_1"`, got.stdout)
}

func TestMainProjectSetupSendsFirstInviteAfterRoleLookupFailure(t *testing.T) {
	const empty = `{"data":[],"has_more":false}`
	const pending = `{"data":[` + setupInvite + `],"has_more":false}`
	server := projectSetupServer(t, []projectSetupStep{
		{"POST", "/organization/projects", `{"name":"Demo"}`, 200, setupProject},
		{"GET", "/projects/proj_created/roles/role_typo", "", 404, `{}`},
		// Resume the same project with the corrected role and send its first invitation.
		{"GET", setupExistingProject, "", 200, setupProject},
		{"GET", "/projects/proj_created/roles/role_1", "", 200, setupGroupRole},
		{"GET", "/organization/invites", "", 200, empty},
		{"GET", "/organization/users", "", 200, empty},
		{"POST", "/organization/invites", `{"email":"alex@example.test","role":"reader","projects":[{"id":"proj_created","role":"member"}]}`, 200, setupInvite},
		{"GET", "/organization/invites/invite_1", "", 200, setupInvite},
		{"GET", setupProjectGroups + "/group_1", "", 404, `{}`},
		{"POST", setupProjectGroups, `{"group_id":"group_1","role":"role_1"}`, 200, setupGroup},
		{"GET", setupRolePath, "", 200, setupGroupRole},
		// Repeating the same command reuses both the invitation and group grant.
		{"GET", setupExistingProject, "", 200, setupProject},
		{"GET", "/projects/proj_created/roles/role_1", "", 200, setupGroupRole},
		{"GET", "/organization/invites", "", 200, pending},
		{"GET", "/organization/invites/invite_1", "", 200, setupInvite},
		{"GET", setupProjectGroups + "/group_1", "", 200, setupGroup},
		{"GET", setupRolePath, "", 200, setupGroupRole},
	}, "Bearer "+setupAdminKey)
	home := t.TempDir()
	common := []string{"--email", "alex@example.test", "--invite", "--group-id", "group_1", "--yes", "--format", "json"}
	first := runProjectSetup(t, server, home, setupAdminKey, append(common, "--name", "Demo", "--group-role-id", "role_typo")...)
	require.NotZero(t, first.code)
	require.Contains(t, first.stderr, "No access changes were made")
	corrected := append(common, "--project-id", "proj_created", "--group-role-id", "role_1", "--send-first-invite")
	for range 2 {
		got := runProjectSetup(t, server, home, setupAdminKey, corrected...)
		require.Zero(t, got.code, "%+v", got)
		var receipt map[string]any
		require.NoError(t, json.Unmarshal([]byte(got.stdout), &receipt))
		require.Equal(t, "invite_1", receipt["invite_id"])
		require.Equal(t, "pending", receipt["invite_status"])
		require.Equal(t, "role_1", receipt["group_role_id"])
	}
}

func TestMainProjectSetupDoesNotRetryUncertainFirstInvite(t *testing.T) {
	const empty = `{"data":[],"has_more":false}`
	server := projectSetupServer(t, []projectSetupStep{
		{"GET", setupExistingProject, "", 200, setupProject},
		{"GET", "/organization/invites", "", 200, empty},
		{"GET", "/organization/users", "", 200, empty},
		{"POST", "/organization/invites", `{"email":"alex@example.test","role":"reader","projects":[{"id":"proj_created","role":"member"}]}`, 503, `{}`},
		{"GET", setupExistingProject, "", 200, setupProject},
		{"GET", "/organization/invites", "", 200, empty},
		{"GET", "/organization/users", "", 200, empty},
	}, "Bearer "+setupAdminKey)
	home := t.TempDir()
	resume := []string{"--project-id", "proj_created", "--email", "alex@example.test", "--invite", "--yes"}
	first := runProjectSetup(t, server, home, setupAdminKey, append(resume, "--send-first-invite")...)
	require.NotZero(t, first.code)
	require.Contains(t, first.stderr, "may have been sent")
	require.Contains(t, first.stderr, "Omit --send-first-invite")
	got := runProjectSetup(t, server, home, setupAdminKey, resume...)
	require.NotZero(t, got.code)
	require.Contains(t, got.stderr, "No matching pending invitation")
}

func TestMainProjectSetupDryRunOnlyOnce(t *testing.T) {
	for _, route := range []string{"projects setup", "org projects bootstrap"} {
		t.Run(route, func(t *testing.T) {
			args := append(strings.Fields(route), "--name", "Demo", "--email", "alex@example.test", "--yes")
			offline := projectSetupServer(t, nil, "")
			for _, flags := range [][]string{
				{"--dry-run", "--dry-run=false"},
				{"--dry-run=false", "--dry-run"},
				{"-dry-run=true", "--dry-run"},
				{"--dry-run=false", "-dry-run=false"},
			} {
				got := runOrgCommand(t, offline, append(args, flags...)...)
				require.NotZero(t, got.code, flags)
				require.Empty(t, got.stdout, flags)
				require.Contains(t, got.stderr, "dry-run", flags)
			}

			preview := runOrgCommand(t, offline, append(args, "--dry-run")...)
			require.Zero(t, preview.code, preview.stderr)
			var plan struct {
				DryRun bool `json:"dry_run"`
			}
			require.NoError(t, json.Unmarshal([]byte(preview.stdout), &plan))
			require.True(t, plan.DryRun)

			server := projectSetupServer(t, projectSetupSteps(), "Bearer "+setupAdminKey)
			applied := runOrgCommand(t, server, append(args, "--dry-run=false")...)
			require.Zero(t, applied.code, applied.stderr)
			require.Contains(t, applied.stdout, "proj_created")
		})
	}
}

func TestMainProjectSetupDryRunAndInvalidChoices(t *testing.T) {
	server := projectSetupServer(t, nil, "")
	got := runProjectSetup(t, server, t.TempDir(), "", "--name", "Demo", "--email", "alex@example.test", "--invite", "--dry-run", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	require.True(t, json.Valid([]byte(got.stdout)))
	resume := []string{"--project-id", "proj_1", "--email", "alex@example.test", "--invite", "--dry-run", "--format", "text"}
	got = runProjectSetup(t, server, t.TempDir(), "", resume...)
	require.Zero(t, got.code)
	require.Contains(t, got.stdout, "Check existing invitation or membership")
	got = runProjectSetup(t, server, t.TempDir(), "", append(resume, "--send-first-invite")...)
	require.Zero(t, got.code)
	require.Contains(t, got.stdout, "Send first invitation")
	for _, flags := range [][]string{
		{"--name", "Demo", "--email", "alex@example.test", "--invite", "--send-first-invite"},
		{"--project-id", "proj_1", "--email", "alex@example.test", "--send-first-invite"},
		{"--name", "Demo", "--project-id", "proj_1", "--email", "alex@example.test"},
		{"--project-id", "proj_1", "--residency", "EU_STORAGE_PROCESSING", "--email", "alex@example.test"},
		{"--name", "Demo", "--group-id", "group_1"},
		{"--name", "Demo", "--group-id", "group_1", "--group-role-id", "role_1", "--invite"},
	} {
		got := runProjectSetup(t, server, t.TempDir(), setupAdminKey, append(flags, "--yes")...)
		require.NotZero(t, got.code)
	}
}

func TestMainProjectSetupProtectsPartialWrites(t *testing.T) {
	for _, tc := range []struct {
		label string
		flags []string
		steps []projectSetupStep
		want  string
	}{
		{"mismatched residency", []string{"--name", "Demo", "--residency", "EU_STORAGE_PROCESSING", "--email", "alex@example.test"},
			[]projectSetupStep{{"POST", "/organization/projects", `{"name":"Demo","residency":"EU_STORAGE_PROCESSING"}`, 200, setupProject}}, "requested residency"},
		{"resume cannot resend an invisible invitation", []string{"--project-id", "proj_created", "--email", "alex@example.test", "--invite"},
			[]projectSetupStep{{"GET", setupExistingProject, "", 200, setupProject}, {"GET", "/organization/invites", "", 200, `{"data":[],"has_more":false}`}, {"GET", "/organization/users", "", 200, `{"data":[],"has_more":false}`}}, "No matching pending invitation"},
		{"conflicting pending invitation", []string{"--project-id", "proj_created", "--email", "alex@example.test", "--invite"},
			[]projectSetupStep{{"GET", setupExistingProject, "", 200, setupProject}, {"GET", "/organization/invites", "", 200, `{"data":[` + strings.Replace(setupInvite, "proj_created", "proj_other", 1) + `],"has_more":false}`}}, "conflicts"},
		{"first invitation refuses expired history", []string{"--project-id", "proj_created", "--email", "alex@example.test", "--invite", "--send-first-invite"},
			[]projectSetupStep{{"GET", setupExistingProject, "", 200, setupProject}, {"GET", "/organization/invites", "", 200, `{"data":[` + strings.Replace(setupInvite, "pending", "expired", 1) + `],"has_more":false}`}, {"GET", "/organization/users", "", 200, `{"data":[],"has_more":false}`}}, "already had an invitation"},
		{"first invitation refuses an existing organization member", []string{"--project-id", "proj_created", "--email", "alex@example.test", "--invite", "--send-first-invite"},
			[]projectSetupStep{{"GET", setupExistingProject, "", 200, setupProject}, {"GET", "/organization/invites", "", 200, `{"data":[],"has_more":false}`}, {"GET", "/organization/users", "", 200, `{"data":[{"id":"user_added","email":"alex@example.test"}],"has_more":false}`}, {"GET", setupExistingProject + "/users/user_added", "", 404, `{}`}}, "already belongs to the organization"},
		{"incomplete list cannot send an invitation", []string{"--name", "Demo", "--email", "alex@example.test", "--invite"},
			[]projectSetupStep{{"POST", "/organization/projects", `{"name":"Demo"}`, 200, setupProject}, {"GET", "/organization/invites", "", 200, `{"data":[],"has_more":true}`}}, "complete invitation list"},
		{"uncertain invitation is never replayed", []string{"--name", "Demo", "--email", "alex@example.test", "--invite"},
			[]projectSetupStep{{"POST", "/organization/projects", `{"name":"Demo"}`, 200, setupProject}, {"GET", "/organization/invites", "", 200, `{"data":[],"has_more":false}`}, {"POST", "/organization/invites", `{"email":"alex@example.test","role":"reader","projects":[{"id":"proj_created","role":"member"}]}`, 503, `{}`}}, "may have been sent"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			got := runProjectSetup(t, projectSetupServer(t, tc.steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey, append(tc.flags, "--yes")...)
			require.NotZero(t, got.code)
			require.Contains(t, got.stderr, tc.want)
			require.Empty(t, got.stdout)
		})
	}
}

func TestMainProjectSetupResumeAfterInviteAcceptance(t *testing.T) {
	accepted := strings.Replace(setupInvite, `"status":"pending"`, `"status":"accepted"`, 1)
	for _, record := range []string{accepted, "", strings.Replace(accepted, `"id":"invite_1",`, "", 1)} {
		list := `{"data":[` + record + `],"has_more":false}`
		steps := []projectSetupStep{
			{"GET", setupExistingProject, "", 200, setupProject},
			{"GET", "/projects/proj_created/roles/role_1", "", 200, setupGroupRole},
			{"GET", "/organization/invites", "", 200, list},
		}
		if record == accepted {
			steps = append(steps, projectSetupStep{"GET", "/organization/invites/invite_1", "", 200, accepted})
		}
		steps = append(steps, []projectSetupStep{
			{"GET", "/organization/users", "", 200, `{"data":[{"id":"user_added","email":"alex@example.test"}],"has_more":false}`},
			{"GET", setupExistingProject + "/users/user_added", "", 200, setupMember},
			{"GET", setupProjectGroups + "/group_1", "", 404, `{}`},
			{"POST", setupProjectGroups, `{"group_id":"group_1","role":"role_1"}`, 200, setupGroup},
			{"GET", setupRolePath, "", 200, setupGroupRole},
		}...)
		got := runProjectSetup(t, projectSetupServer(t, steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey, "--project-id", "proj_created", "--email", "alex@example.test", "--invite", "--group-id", "group_1", "--group-role-id", "role_1", "--yes", "--format", "json")
		require.Zero(t, got.code, "%+v", got)
		require.Contains(t, got.stdout, "user_added")
		require.Contains(t, got.stdout, "role_1")
	}
}

func TestMainProjectSetupResolvesPredefinedGroupRole(t *testing.T) {
	const bare = "role-api-project-member"
	const scoped = bare + "__api-project__proj_created"
	const role = `{"id":"` + scoped + `","predefined_role":true}`
	got := runProjectSetup(t, projectSetupServer(t, []projectSetupStep{
		{"GET", setupExistingProject, "", 200, setupProject},
		{"GET", "/projects/proj_created/roles/" + bare, "", 200, role},
		{"GET", setupProjectGroups + "/group_1", "", 200, setupGroup},
		{"GET", "/projects/proj_created/groups/group_1/roles/" + scoped, "", 404, `{}`},
		{"POST", "/projects/proj_created/groups/group_1/roles", `{"role_id":"` + scoped + `"}`, 200, `{"group":{"id":"group_1"},"role":` + role + `}`},
		{"GET", "/projects/proj_created/groups/group_1/roles/" + scoped, "", 200, role},
	}, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey, "--project-id", "proj_created", "--group-id", "group_1", "--group-role-id", bare, "--yes", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	require.Contains(t, got.stdout, scoped)
}

func TestMainProjectSetupRejectsUnrelatedResolvedRole(t *testing.T) {
	for _, response := range []string{
		`{"id":"role-api-project-owner__api-project__proj_created","predefined_role":true}`,
		`{"id":"role-api-project-member__api-project__proj_other","predefined_role":true}`,
		`{"id":"role-api-project-member__api-project__proj_created","predefined_role":false}`,
	} {
		got := runProjectSetup(t, projectSetupServer(t, []projectSetupStep{
			{"GET", setupExistingProject, "", 200, setupProject},
			{"GET", "/projects/proj_created/roles/role-api-project-member", "", 200, response},
		}, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey, "--project-id", "proj_created", "--group-id", "group_1", "--group-role-id", "role-api-project-member", "--yes")
		require.NotZero(t, got.code)
		require.Contains(t, got.stderr, "No access changes were made")
	}
}

func TestMainProjectSetupRejectsAmbiguousInvitationRoles(t *testing.T) {
	const member = `{"id":"proj_created","role":"member"}`
	const owner = `{"id":"proj_created","role":"owner"}`
	for _, tc := range []struct {
		name, status, projects string
		atReadback             bool
	}{
		{"pending list, member first", "pending", member + "," + owner, false},
		{"accepted list, owner first", "accepted", owner + "," + member, false},
		{"invitation readback, member first", "pending", member + "," + owner, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ambiguous := strings.Replace(strings.Replace(setupInvite, member, tc.projects, 1), `"status":"pending"`, `"status":"`+tc.status+`"`, 1)
			listRecord := ambiguous
			if tc.atReadback {
				listRecord = setupInvite
			}
			steps := []projectSetupStep{
				{"GET", setupExistingProject, "", 200, setupProject},
				{"GET", "/projects/proj_created/roles/role_1", "", 200, setupGroupRole},
				{"GET", "/organization/invites", "", 200, `{"data":[` + listRecord + `],"has_more":false}`},
			}
			if tc.atReadback {
				steps = append(steps, projectSetupStep{"GET", "/organization/invites/invite_1", "", 200, ambiguous})
			}
			got := runProjectSetup(t, projectSetupServer(t, steps, "Bearer "+setupAdminKey), t.TempDir(), setupAdminKey, "--project-id", "proj_created", "--email", "alex@example.test", "--invite", "--group-id", "group_1", "--group-role-id", "role_1", "--yes")
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "conflicting roles")
		})
	}
}
