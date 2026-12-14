package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	orgCommandProject  = `{"object":"organization.project","id":"proj_created","name":"production","status":"active","residency":"EU_STORAGE_PROCESSING"}`
	orgCommandProjects = `{"object":"list","data":[` + orgCommandProject + `],"has_more":false}`
	orgCommandEmpty    = `{"object":"list","data":[],"has_more":false}`
)

func runOrgCommand(t *testing.T, server *httptest.Server, args ...string) mainDispatchResult {
	t.Helper()
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey, "OPENAI_API_KEY=" + setupMemberKey, "NO_COLOR=1"}
	result := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "--format", "json"}, args...)...)
	require.NotContains(t, result.stdout+result.stderr, setupAdminKey)
	return result
}

func TestMainOrgProjectCommands(t *testing.T) {
	list := projectSetupServer(t, []projectSetupStep{{"GET", "/organization/projects", "", 200, orgCommandProjects}}, "Bearer "+setupAdminKey)
	got := runOrgCommand(t, list, "admin", "org", "projects", "list")
	require.Zero(t, got.code, got.stderr)
	require.Contains(t, got.stdout, "proj_created")
	for _, tc := range []struct {
		name, supplied, returned string
		status                   int
	}{
		{"production", "production", orgCommandProject, 200},
		{"at-prefixed name stays literal", "@synthetic.txt", orgCommandProject, 200},
		{"backslash in a literal name", `\@synthetic.txt`, orgCommandProject, 200},
		{"eligibility denial", "production", `{"error":{"message":"geography_not_supported","code":"geography_not_supported"}}`, 400},
		{"retryable failure", "production", `{"error":{"message":"unavailable"}}`, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"name":%q,"residency":"EU_STORAGE_PROCESSING"}`, tc.supplied)
			server := projectSetupServer(t, []projectSetupStep{{"POST", "/organization/projects", body, tc.status, tc.returned}}, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, "admin", "org", "projects", "create", tc.supplied, "--geography", "eu")
			if tc.status == 200 {
				require.Zero(t, got.code, got.stderr)
				require.Contains(t, got.stdout, "proj_created")
			} else {
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
			}
		})
	}
}

func TestMainOrgInvitesAndVerifiesOnce(t *testing.T) {
	const email = "alice@example.com"
	invite := strings.ReplaceAll(setupInvite, "alex@example.test", email)
	server := projectSetupServer(t, []projectSetupStep{
		{"GET", "/organization/projects", "", 200, orgCommandProjects},
		{"GET", "/organization/invites", "", 200, orgCommandEmpty},
		{"GET", "/organization/users", "", 200, orgCommandEmpty},
		{"POST", "/organization/invites", `{"email":"alice@example.com","role":"reader","projects":[{"id":"proj_created","role":"member"}]}`, 200, invite},
		{"GET", "/organization/invites/invite_1", "", 200, invite},
		{"GET", "/organization/projects", "", 200, orgCommandProjects},
		{"GET", "/organization/invites", "", 200, `{"data":[` + invite + `],"has_more":false}`},
		{"GET", "/organization/invites/invite_1", "", 200, invite},
	}, "Bearer "+setupAdminKey)
	for range 2 {
		got := runOrgCommand(t, server, "org", "members", "invite", email, "--project", "production")
		require.Zero(t, got.code, got.stderr)
		require.Contains(t, got.stdout, "pending")
	}
}

func TestMainOrgFreshInviteConfirmsOnlyRequestedProject(t *testing.T) {
	extraProject := strings.Replace(setupInvite, `"projects":[`, `"projects":[{"id":"proj_other","role":"owner"},`, 1)
	for _, tc := range []struct {
		name, created, retrieved string
	}{
		{"unexpected project in create", extraProject, ""},
		{"unexpected project in readback", setupInvite, extraProject},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []projectSetupStep{
				{"GET", "/organization/projects", "", 200, orgCommandProjects},
				{"GET", "/organization/invites", "", 200, orgCommandEmpty},
				{"GET", "/organization/users", "", 200, orgCommandEmpty},
				{"POST", "/organization/invites", `{"email":"alex@example.test","role":"reader","projects":[{"id":"proj_created","role":"member"}]}`, 200, tc.created},
			}
			if tc.retrieved != "" {
				steps = append(steps, projectSetupStep{"GET", "/organization/invites/invite_1", "", 200, tc.retrieved})
			}
			server := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, "org", "members", "invite", "alex@example.test", "--project", "production")
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "exactly one project")
		})
	}
}

func TestMainOrgGrantsOnlyRequestedProjectRole(t *testing.T) {
	const roleID = "role-api-project-member__api-project__proj_created"
	const role = `{"id":"` + roleID + `","name":"Project Member","resource_type":"api.project","predefined_role":true}`
	server := projectSetupServer(t, []projectSetupStep{
		{"GET", "/organization/projects", "", 200, orgCommandProjects},
		{"GET", "/organization/groups", "", 200, `{"data":[{"id":"group_1","name":"engineering"}],"has_more":false}`},
		{"GET", "/projects/proj_created/roles", "", 200, `{"data":[` + role + `],"has_more":false}`},
		{"GET", setupProjectGroups + "/group_1", "", 404, `{"error":{"message":"absent"}}`},
		{"POST", setupProjectGroups, `{"group_id":"group_1","role":"` + roleID + `"}`, 200, setupGroup},
		{"GET", "/projects/proj_created/groups/group_1/roles/" + roleID, "", 200, role},
	}, "Bearer "+setupAdminKey)
	got := runOrgCommand(t, server, "org", "groups", "grant", "engineering", "--project", "production", "--role", "member")
	require.Zero(t, got.code, got.stderr)
	require.Contains(t, got.stdout, roleID)
}

func TestMainOrgGrantFindsExactGroupIDOnLaterPage(t *testing.T) {
	const roleID = "role-api-project-member__api-project__proj_created"
	const role = `{"id":"` + roleID + `","name":"Project Member","resource_type":"api.project","predefined_role":true}`
	for _, target := range []string{"0123456789abcdef0123456789abcdef", "group_example", "tenantgrp_example", "ttngrp_example", "TenantGroup_example"} {
		t.Run(target, func(t *testing.T) {
			server := projectSetupServer(t, []projectSetupStep{
				{"GET", "/organization/projects", "", 200, orgCommandProjects},
				// The display name matches, but this unrelated ID cannot be used in a grant.
				{"GET", "/organization/groups?limit=100", "", 200, `{"data":[{"id":"legacy.group","name":"` + target + `"}],"has_more":true,"next":"page_two"}`},
				{"GET", "/organization/groups?limit=100&after=page_two", "", 200, `{"data":[{"id":"` + target + `","name":"engineering"}],"has_more":false}`},
				{"GET", "/projects/proj_created/roles", "", 200, `{"data":[` + role + `],"has_more":false}`},
				{"GET", setupProjectGroups + "/" + target, "", 404, `{}`},
				{"POST", setupProjectGroups, `{"group_id":"` + target + `","role":"` + roleID + `"}`, 200, strings.ReplaceAll(setupGroup, "group_1", target)},
				{"GET", "/projects/proj_created/groups/" + target + "/roles/" + roleID, "", 200, role},
			}, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, "org", "groups", "grant", target, "--project", "production")
			require.Zero(t, got.code, got.stderr)
			require.Contains(t, got.stdout, target)
		})
	}
}

func TestMainOrgKeySelectorKeepsGlobalProjectHeader(t *testing.T) {
	for _, header := range []string{"", "proj_header"} {
		t.Run("header="+header, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				assert.Equal(t, header, r.Header.Get("OpenAI-Project"))
				assert.Equal(t, "Bearer "+setupAdminKey, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/organization/projects":
					_, _ = io.WriteString(w, orgCommandProjects)
				case "/organization/projects/proj_created/api_keys":
					assert.Equal(t, "any", r.URL.Query().Get("owner_project_access"))
					_, _ = io.WriteString(w, `{"data":[{"id":"key_found","object":"organization.project.api_key"}],"has_more":false}`)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			args := []string{"org", "keys", "list", "--project", "production", "--owner-project-access", "any"}
			if header != "" {
				args = append([]string{"--project", header}, args...)
			}
			got := runOrgCommand(t, server, args...)
			require.Zero(t, got.code, got.stderr)
			require.Contains(t, got.stdout, "key_found")
			require.EqualValues(t, 2, count.Load())
		})
	}
}

func TestMainOrgReportRoutes(t *testing.T) {
	for _, tc := range []struct{ action, paths, field string }{
		{"usage", "/organization/usage/", "activities"},
		{"costs", "/organization/costs", "project"},
		{"audit", "/organization/projects", "findings"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				assert.Equal(t, "GET", r.Method)
				assert.True(t, strings.HasPrefix(r.URL.Path, tc.paths), r.URL.Path)
				assert.Equal(t, "Bearer "+setupAdminKey, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				if tc.action == "audit" {
					assert.Equal(t, "/organization/projects", r.URL.Path)
					_, _ = io.WriteString(w, `{"object":"list","data":[],"has_more":false,"first_id":null,"last_id":null}`)
					return
				}
				_, _ = io.WriteString(w, `{"object":"page","data":[],"has_more":false,"next_page":null}`)
			}))
			defer server.Close()
			args := []string{"org", tc.action}
			if tc.action != "audit" {
				args = append(args, "report", "--since", "30d", "--group-by", "project")
			}
			got := runOrgCommand(t, server, args...)
			require.Zero(t, got.code, got.stderr)
			require.Contains(t, got.stdout, tc.field)
			require.Positive(t, count.Load())
		})
	}
}

func TestMainOrgReportsLastMonth(t *testing.T) {
	before := time.Now().UTC()
	checkMonth := func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		start, err := strconv.ParseInt(query.Get("start_time"), 10, 64)
		assert.NoError(t, err)
		end, err := strconv.ParseInt(query.Get("end_time"), 10, 64)
		assert.NoError(t, err)
		until := time.Unix(end, 0).UTC()
		assert.Equal(t, 1, until.Day())
		assert.EqualValues(t, 0, end%86400)
		assert.Equal(t, until.AddDate(0, -1, 0).Unix(), start)
		assert.False(t, until.After(time.Now()))
		assert.True(t, before.Before(until.AddDate(0, 1, 0)))
		_, _ = io.WriteString(w, `{"object":"page","data":[],"has_more":false,"next_page":null}`)
	}
	costs, costRequests := costReportServer(t, checkMonth)
	usage, usageRequests := usageReportFixture(t, "embeddings", "project_id", checkMonth)
	got := runMainDispatchWithEnv(t, "bash", costReportEnv(costs), "openai", "org", "costs", "report", "--period", "last-month")
	require.Zero(t, got.code, got.stderr)
	require.EqualValues(t, 1, costRequests.Load())
	got = runMainDispatchWithEnv(t, "bash", usageReportEnv(usage), "openai", "org", "usage", "report", "--period", "last-month", "--activity", "embeddings")
	require.Zero(t, got.code, got.stderr)
	require.EqualValues(t, 1, usageRequests.Load())
}

func TestMainOrgReportRejectsUnsafeLabels(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		row  string
	}{
		{"currency", []string{"costs", "report"}, `{"object":"organization.costs.result","project_id":"proj_demo","amount":{"value":1,"currency":"synthetic-usage-report-admin"}}`},
		{"line item", []string{"costs", "report", "--group-by", "line-item"}, `{"object":"organization.costs.result","line_item":"prefix-synthetic-usage-report-project","amount":{"value":1,"currency":"usd"}}`},
		{"project", []string{"usage", "report", "--activity", "completions"}, `{"object":"organization.usage.completions.result","project_id":"synthetic-usage-report-admin","num_model_requests":1,"input_tokens":5,"output_tokens":2}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == summaryCostsPath {
					_, _ = io.WriteString(w, costReportPage(tc.row, "", false))
					return
				}
				_, _ = io.WriteString(w, usageReportPage(tc.row, "", false))
			})
			for _, format := range [][]string{{"--format", "text"}, {"--format", "json"}, {"--export", "csv"}} {
				args := append([]string{"openai", "org"}, tc.args...)
				args = append(args, "--from", costReportFrom, "--to", costReportTo, "--format-error", "json")
				got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), append(args, format...)...)
				require.Equal(t, 1, got.code, "%v", format)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "invalid report label")
				require.Contains(t, got.stderr, "OPENAI_BASE_URL")
				require.NotContains(t, got.stderr, "synthetic-usage-report-")
			}
		})
	}
}

func TestMainOrgReportChecksComparisonLabels(t *testing.T) {
	server, seen := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		row := ""
		if r.URL.Query().Get("start_time") == costReportStart {
			row = `{"object":"organization.costs.result","project_id":"proj_demo","amount":{"value":1,"currency":"synthetic-cost-report-admin"}}`
		}
		_, _ = io.WriteString(w, costReportPage(row, "", false))
	})
	got := runMainDispatchWithEnv(t, "bash", costReportEnv(server), "openai", "org", "costs", "report",
		"--from", costReportTo, "--to", "2026-10-15", "--compare", "previous")
	require.EqualValues(t, 2, seen.Load())
	require.Equal(t, 1, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "invalid report label")
	require.Contains(t, got.stderr, "OPENAI_BASE_URL")
	require.NotContains(t, got.stderr, "synthetic-cost-report-admin")
}

func TestMainOrgReportKeepsAPIKeyIDs(t *testing.T) {
	server, _ := usageReportFixture(t, "completions", "api_key_id", func(w http.ResponseWriter, r *http.Request) {
		row := `{"object":"organization.usage.completions.result","api_key_id":"key_1234567890","num_model_requests":1,"input_tokens":5,"output_tokens":2}`
		_, _ = io.WriteString(w, usageReportPage(row, "", false))
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "org", "usage", "report",
		"--period", "last-month", "--activity", "completions", "--group-by", "api-key", "--format", "json")
	require.Zero(t, got.code, got.stderr)
	require.Contains(t, got.stdout, "key_1234567890")
	require.Empty(t, got.stderr)
}

func TestMainOrgReportPeriodValidation(t *testing.T) {
	for _, resource := range []string{"costs", "usage"} {
		for _, args := range [][]string{
			{"--period="}, {"--period", "30d"}, {"--period", "last-month", "--since", "30d"},
			{"--period", "last-month", "--from", "2026-09-01", "--to", "2026-10-01"},
			{"--period", "last-month", "--to="}, {"--since", "last-month"},
		} {
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=http://127.0.0.1:1", "OPENAI_ADMIN_KEY=synthetic-admin"},
				append([]string{"openai", "org", resource, "report"}, args...)...)
			require.Equal(t, 1, got.code, "%s %v: %+v", resource, args, got)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "--period", "%s %v", resource, args)
		}
	}
}

func TestMainOrgCreateCombinesFlagsAndStdin(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		args        []string
		valid       bool
	}{
		{"piped geography", `{"name":"production","geography":"eu"}`, nil, true},
		{"piped and explicit geography", `{"geography":"us"}`, []string{"production", "--geography", "eu"}, false},
		{"piped residency and explicit geography", `{"residency":"US_STORAGE_PROCESSING"}`, []string{"production", "--geography", "eu"}, false},
		{"piped and positional name", `{"name":"different"}`, []string{"production"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []projectSetupStep
			if tc.valid {
				steps = []projectSetupStep{{"POST", "/organization/projects", `{"name":"production","residency":"EU_STORAGE_PROCESSING"}`, 200, orgCommandProject}}
			}
			server := projectSetupServer(t, steps, "Bearer "+setupAdminKey)
			file, err := os.CreateTemp(t.TempDir(), "stdin")
			require.NoError(t, err)
			defer file.Close()
			_, err = file.WriteString(tc.input)
			require.NoError(t, err)
			_, err = file.Seek(0, 0)
			require.NoError(t, err)
			env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=" + setupAdminKey}
			got := runMainDispatchWithStdin(t, "bash", env, file, append([]string{"openai", "admin", "org", "projects", "create"}, tc.args...)...)
			if tc.valid {
				require.Zero(t, got.code, got.stderr)
			} else {
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
			}
		})
	}
}

func TestMainOrgAccessResolutionStopsBeforeWrites(t *testing.T) {
	for _, c := range [][]string{{"members", "invite", "alice@example.com"}, {"groups", "grant", "engineering"}, {"keys", "list"}} {
		for _, row := range []struct{ name, target, data, diagnostic string }{
			{"missing", "production", orgCommandEmpty, "No visible project"},
			{"ambiguous", "production", `{"data":[` + orgCommandProject + `,{"id":"proj_two","name":"production","status":"active"}],"has_more":false}`, "Multiple projects"},
			{"unavailable ID", "proj_previous", `{"data":[{"id":"proj_current","name":"proj_previous","status":"active"}],"has_more":false}`, "No visible project matches that ID"},
		} {
			t.Run(strings.Join(c[:2], "_")+"/"+row.name, func(t *testing.T) {
				server := projectSetupServer(t, []projectSetupStep{{"GET", "/organization/projects", "", 200, row.data}}, "Bearer "+setupAdminKey)
				args := append([]string{"org"}, c...)
				args = append(args, "--project", row.target)
				got := runOrgCommand(t, server, args...)
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, row.diagnostic)
			})
		}
	}
}
