package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestOrgProjectLookupChecksEveryPage(t *testing.T) {
	const (
		start = `{"data":[{"id":"proj_archive","name":"production","status":"archived"},{"id":"proj_one","name":"production","status":"active"}],"last_id":"proj_one","has_more":true}`
		end   = `{"data":[{"id":"proj_two","name":"production","status":"active"},{"id":"proj_three","name":"proj_one"}],"has_more":false}`
	)
	for _, tc := range []struct {
		name, target, endPage, want, wantError string
		status                                 int
	}{
		{name: "second match blocks resolution", target: "production", endPage: end, wantError: "Multiple projects", status: 200},
		{name: "real ID takes precedence over another name", target: "proj_one", endPage: end, want: "proj_one", status: 200},
		{name: "archived ID cannot select a name on the next page", target: "proj_archive", endPage: `{"data":[{"id":"proj_other","name":"proj_archive","status":"active"}],"has_more":false}`, wantError: "No visible project matches that ID", status: 200},
		{name: "ID prefix is case sensitive", target: "Proj_Operations", endPage: `{"data":[{"id":"proj_other","name":"Proj_Operations","status":"active"}],"has_more":false}`, want: "proj_other", status: 200},
		{name: "archived names do not cause ambiguity", target: "production", endPage: `{"data":[],"has_more":false}`, want: "proj_one", status: 200},
		{name: "late request failure withholds early result", target: "production", endPage: `{"error":{"message":"private test text"}}`, wantError: "HTTP 403", status: 403},
		{name: "renamed project", target: "production", endPage: `{"data":[{"id":"proj_one","name":"staging","status":"active"}],"has_more":false}`, wantError: "changed during lookup", status: 200},
		{name: "archived after first page", target: "production", endPage: `{"data":[{"id":"proj_one","name":"production","status":"archived"}],"has_more":false}`, wantError: "changed during lookup", status: 200},
		{name: "repeated identical active project", target: "production", endPage: `{"data":[{"id":"proj_one","name":"production","status":"active"}],"has_more":false}`, want: "proj_one", status: 200},
		{name: "no continuation cursor", target: "production", endPage: `{"data":[],"has_more":true}`, wantError: "incomplete", status: 200},
		{name: "nonadvancing cursor", target: "production", endPage: start, wantError: "incomplete", status: 200},
		{name: "unnamed active project could hide another match", target: "production", endPage: `{"data":[{"id":"proj_two","status":"active"}],"has_more":false}`, wantError: "incomplete", status: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				require.Equal(t, "/organization/projects", r.URL.Path)
				require.Equal(t, "false", r.URL.Query().Get("include_archived"))
				w.Header().Set("Content-Type", "application/json")
				if requests == 1 {
					_, _ = w.Write([]byte(start))
					return
				}
				require.Equal(t, "proj_one", r.URL.Query().Get("after"))
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.endPage))
			}))
			defer s.Close()
			client := openai.NewClient(option.WithBaseURL(s.URL), option.WithUnsafeAllowHTTP(), option.WithAdminAPIKey("synthetic-admin"), option.WithMaxRetries(0))
			id, err := resolveOrgProject(context.Background(), &cli.Command{}, client.Admin.Organization, tc.target)
			require.Equal(t, tc.want, id)
			require.Equal(t, 2, requests)
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantError)
				require.NotContains(t, err.Error(), "private test text")
			}
		})
	}
}

func TestOrgLookupUsesScopedPredefinedRole(t *testing.T) {
	var requests int
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		require.Equal(t, "/projects/proj_two/roles", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			_, _ = w.Write([]byte(`{"data":[{"id":"custom_role","name":"member","resource_type":"api.project","predefined_role":false},{"id":"role-api-project-member__api-project__proj_else","name":"Project Member","resource_type":"api.project","predefined_role":true}],"has_more":true,"next":"opaque/+cursor="}`))
			return
		}
		require.Equal(t, "opaque/+cursor=", r.URL.Query().Get("after"))
		_, _ = w.Write([]byte(`{"data":[{"id":"role-api-project-member__api-project__proj_two","name":"Project Member","resource_type":"api.project","predefined_role":true}],"has_more":false,"next":null}`))
	}))
	defer s.Close()
	client := openai.NewClient(option.WithBaseURL(s.URL), option.WithUnsafeAllowHTTP(), option.WithAdminAPIKey("synthetic-admin"), option.WithMaxRetries(0))
	id, err := resolveOrgProjectRole(context.Background(), &cli.Command{}, client.Admin.Organization, "proj_two", "member")
	require.NoError(t, err)
	require.Equal(t, "role-api-project-member__api-project__proj_two", id)
	require.Equal(t, 2, requests)
}
