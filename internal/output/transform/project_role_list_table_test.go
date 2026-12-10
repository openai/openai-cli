package transform

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProjectRoleListTable(t *testing.T) {
	const catalog = "(resource) admin.organization.roles > (method) list"
	const assignments = "(resource) admin.organization.projects.users.roles > (method) list"
	const fields = `"id":"role_full_identifier","name":"Reader","resource_type":"api.project","predefined_role":false`
	const details = `,"object":"role","description":"Read project data"`
	for _, tc := range []struct {
		name, operation, fields string
		want                    []string
	}{
		{"populated permissions", catalog, details + `,"permissions":["files.read"]`, []string{"Reader", "role_full_identifier", "api.project", "Custom", "1"}},
		{"empty permissions", catalog, details + `,"permissions":[]`, []string{"Reader", "role_full_identifier", "api.project", "Custom", "0"}},
		{"null sources", assignments, `,"permissions":[],"assignment_sources":null`, []string{"Reader", "role_full_identifier", "api.project", "Custom", "0", "-"}},
		{"empty sources", assignments, `,"permissions":[],"assignment_sources":[]`, []string{"Reader", "role_full_identifier", "api.project", "Custom", "0", "0"}},
		{"unfamiliar metadata", catalog, details + `,"permissions":[],"new_field":{"detail":"preserve"}`, nil},
		{"duplicate field", catalog, details + `,"name":"Other","permissions":[]`, nil},
		{"wrong permission type", catalog, details + `,"permissions":[1]`, nil},
		{"wrong source type", assignments, `,"permissions":[],"assignment_sources":[null]`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table, err := ProjectListTable(t.Context(), tc.operation, []gjson.Result{gjson.Parse("{" + fields + tc.fields + "}")})
			require.NoError(t, err)
			if tc.want == nil {
				require.Empty(t, table.Headers)
				return
			}
			require.Equal(t, [][]string{tc.want}, table.Rows)
			require.Equal(t, "ROLE ID", table.Headers[table.ProtectedColumn])
			if tc.operation == assignments {
				require.Equal(t, "SOURCES", table.Headers[len(table.Headers)-1])
			}
		})
	}
}
