//go:build !windows

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

const roleCatalogFixture = `{"id":%q,"name":%q,"description":"Read resources","object":"role","permissions":["files.read","models.read"],"predefined_role":false,"resource_type":"api.project"}`
const roleAssignmentFixture = `{"id":%q,"name":%q,"description":"Read resources","permissions":["files.read","models.read"],"predefined_role":true,"resource_type":"api.organization","assignment_sources":%s,"created_at":1700000000,"created_by":"user_fixture","created_by_user_obj":{"name":"Test user"},"metadata":{"label":"demo"},"updated_at":1700000000}`

func roleFixtureList(records, next string) string {
	return fmt.Sprintf(`{"object":"list","data":[%s],"has_more":%t,"next":%q}`, records, next != "", next)
}

func TestMainRoleListTable(t *testing.T) {
	const firstID = "role_fixture_complete_001"
	const secondID = "role_fixture_complete_002"
	catalog := fmt.Sprintf(roleCatalogFixture, firstID, "Build operator") + "," +
		fmt.Sprintf(roleCatalogFixture, secondID, "Artifact reader")
	assignments := fmt.Sprintf(roleAssignmentFixture, firstID, "Build operator", "null") + "," +
		fmt.Sprintf(roleAssignmentFixture, secondID, "Artifact reader", `[{"principal_id":"group_fixture","principal_type":"group"}]`)
	for _, tc := range []struct {
		path   string
		args   []string
		source string
	}{
		{"/v1/organization/roles", []string{"admin", "roles", "list"}, ""},
		{"/v1/organization/roles", []string{"admin", "organization", "roles", "list"}, ""},
		{"/v1/projects/proj_fixture/roles", []string{"admin", "organization", "projects", "roles", "list", "--project-id", "proj_fixture"}, ""},
		{"/v1/organization/users/user_fixture/roles", []string{"admin", "organization", "users", "roles", "list", "--user-id", "user_fixture"}, "SOURCES"},
		{"/v1/organization/groups/group_fixture/roles", []string{"admin", "organization", "groups", "roles", "list", "--group-id", "group_fixture"}, "SOURCES"},
		{"/v1/projects/proj_fixture/users/user_fixture/roles", []string{"admin", "organization", "projects", "users", "roles", "list", "--project-id", "proj_fixture", "--user-id", "user_fixture"}, "SOURCES"},
		{"/v1/projects/proj_fixture/groups/group_fixture/roles", []string{"admin", "organization", "projects", "groups", "roles", "list", "--project-id", "proj_fixture", "--group-id", "group_fixture"}, "SOURCES"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			records := catalog
			if tc.source != "" {
				records = assignments
			}
			server, requests := globalFlagsServer(t, roleFixtureList(records, ""))
			screen := runResourceListObserver(t, map[string]any{
				"endpoint": server.URL, "home": t.TempDir(), "args": slices.Concat([]string{"openai"}, tc.args),
				"mode": "populated", "action": "discover", "expected": 0, "width": 120, "height": 48,
			})
			require.Regexp(t, `NAME *ROLE ID *RESOURCE *KIND *PERMISSIONS`, screen)
			require.Contains(t, screen, firstID)
			require.Contains(t, screen, secondID)
			require.NotContains(t, screen, "Description:")
			if tc.source != "" {
				require.Contains(t, screen, tc.source)
				require.Regexp(t, `Predefined *2 +-`, screen)
				require.Regexp(t, `Predefined *2 +1`, screen)
			}
			request := globalFlagsOneRequest(t, requests)
			require.Equal(t, http.MethodGet, request.method)
			require.Equal(t, tc.path, request.path)
		})
	}
}

func TestMainRoleListTableDisplayModes(t *testing.T) {
	const firstID = "role_fixture_complete_001"
	const secondID = "role_fixture_complete_002"
	first := fmt.Sprintf(roleCatalogFixture, firstID, "Build operator")
	second := fmt.Sprintf(roleCatalogFixture, secondID, "Artifact reader")
	for _, tc := range []struct {
		name, action, want, omit string
		flags                    []string
		width                    int
		empty                    bool
	}{
		{"normal width", "discover", "ROLE ID", "Description:", nil, 80, false},
		{"full-screen pager", "discover", "ROLE ID", "Description:", []string{"--pager"}, 100, false},
		{"narrow fallback", "print-return", "Description: Read resources", "ROLE ID", []string{"--browse=false"}, 37, false},
		{"explicit text", "print-return", "files.read", "ROLE ID", []string{"--format", "text"}, 100, false},
		{"empty", "discover", "No results.", "ROLE ID", nil, 100, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := first + "," + second
			if tc.empty {
				records = ""
			}
			server, requests := globalFlagsServer(t, roleFixtureList(records, ""))
			args := append([]string{"openai", "admin", "roles", "list"}, tc.flags...)
			screen := runResourceListObserver(t, map[string]any{
				"endpoint": server.URL, "home": t.TempDir(), "args": args, "mode": "populated", "action": tc.action,
				"expected": 0, "width": tc.width, "height": 46,
			})
			require.Contains(t, screen, tc.want)
			require.NotContains(t, screen, tc.omit)
			if !tc.empty {
				require.Contains(t, screen, firstID)
				require.Contains(t, screen, secondID)
			}
			require.Equal(t, "/v1/organization/roles", globalFlagsOneRequest(t, requests).path)
		})
	}

	t.Run("page continuation", func(t *testing.T) {
		cursors := make(chan string, 4)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			cursor := req.URL.Query().Get("after")
			cursors <- cursor
			w.Header().Set("Content-Type", "application/json")
			switch cursor {
			case "":
				io.WriteString(w, roleFixtureList(first, "second"))
			case "second":
				io.WriteString(w, roleFixtureList(second, ""))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		t.Cleanup(server.Close)
		screen := runResourceListObserver(t, map[string]any{
			"endpoint": server.URL, "home": t.TempDir(), "args": []string{"openai", "admin", "roles", "list", "--browse=false", "--max-items", "-1"},
			"mode": "populated", "action": "print-return", "expected": 0, "width": 120, "height": 46,
		})
		require.Regexp(t, `(?s)ROLE ID.*`+firstID+`.*`+secondID, screen)
		require.Equal(t, 2, len(cursors))
		require.Empty(t, <-cursors)
		require.Equal(t, "second", <-cursors)
	})
}
