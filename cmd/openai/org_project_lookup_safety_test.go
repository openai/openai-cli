package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainOrgAccessStopsWhenAProjectNameIsMissing(t *testing.T) {
	const firstPage = `{"data":[{"id":"proj_match","name":"production","status":"active"}],"has_more":true,"last_id":"proj_match"}`
	const lastPage = `{"data":[{"id":"proj_unknown","status":"active"}],"has_more":false}`
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"invite", []string{"org", "members", "invite", "alice@example.com", "--project", "production"}},
		{"grant", []string{"org", "groups", "grant", "engineering", "--project", "production", "--role", "member"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A match on the first page is insufficient when the last page omits an active project's name.
			server := projectSetupServer(t, []projectSetupStep{
				{"GET", "/organization/projects", "", 200, firstPage},
				{"GET", "/organization/projects", "", 200, lastPage},
			}, "Bearer "+setupAdminKey)
			got := runOrgCommand(t, server, tc.args...)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
		})
	}
}
