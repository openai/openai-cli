package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestReportProjectNamesRejectAmbiguousDirectory(t *testing.T) {
	const first = `{"data":[{"id":"proj_a","name":"Alpha"}],"last_id":"proj_a","has_more":true}`
	const valid = `{"id":"proj_b","name":"Beta","object":"organization.project","status":"archived","future":42}`
	ids := map[string]bool{"proj_a": true, "proj_b": true, "proj_c": true, "proj_missing\u034f": true}
	for _, tc := range []struct {
		name, last string
		want       map[string]string
	}{
		{"archived and unnamed", `{"object":"list","data":[` + valid + `,{"id":"proj_c","name":null}],"has_more":false,"error":null}`, map[string]string{"proj_a": "Alpha", "proj_b": "Beta"}},
		{"empty and omitted names", `{"data":[{"id":"proj_b","name":""},{"id":"proj_c"}],"has_more":false}`, map[string]string{"proj_a": "Alpha"}},
		{"duplicate outside report on last page", `{"data":[{"id":"proj_d","name":"Alpha","status":"archived"}],"has_more":false}`, map[string]string{"proj_a": "Alpha (proj_a)"}},
		{
			"literal ID and suffix outside report",
			`{"data":[{"id":"proj_b","name":"Alpha (proj_d)"},{"id":"proj_c","name":"proj_d"},{"id":"proj_d","name":"Alpha"}],"has_more":false}`,
			map[string]string{"proj_a": "Alpha (proj_a)", "proj_b": "Alpha (proj_d) (proj_b)", "proj_c": "proj_d (proj_c)"},
		},
		{
			"combining grapheme joiner in a generated label",
			`{"data":[{"id":"proj_b","name":"Alpha (proj_a\u034f)"},{"id":"proj_d","name":"Alpha","status":"archived"}],"has_more":false}`,
			map[string]string{"proj_a": "Alpha (proj_a)", "proj_b": "Alpha (proj_a\u034f) (proj_b)"},
		},
		{
			"variation selectors in a literal ID and suffix",
			`{"data":[{"id":"proj_b","name":"proj_\ufe0ed"},{"id":"proj_c","name":"Alpha (proj_d\ufe0f)"},{"id":"proj_d","name":null}],"has_more":false}`,
			map[string]string{"proj_a": "Alpha", "proj_b": "proj_\ufe0ed (proj_b)", "proj_c": "Alpha (proj_d\ufe0f) (proj_c)"},
		},
		{
			"report ID absent from directory",
			`{"data":[{"id":"proj_b","name":"proj_missing\u034f"},{"id":"proj_c","name":"Alpha (proj_missing)"}],"has_more":false}`,
			map[string]string{"proj_a": "Alpha", "proj_b": "proj_missing\u034f (proj_b)", "proj_c": "Alpha (proj_missing) (proj_c)"},
		},
		{
			"shared name preserves original spelling",
			`{"data":[{"id":"proj_b","name":"Al\u034fpha"},{"id":"proj_c","name":"Support \u2764\ufe0f"}],"has_more":false}`,
			map[string]string{"proj_a": "Alpha (proj_a)", "proj_b": "Al\u034fpha (proj_b)", "proj_c": "Support \u2764\ufe0f"},
		},
		{
			"invisible name falls back to ID",
			`{"data":[{"id":"proj_b","name":"\u034f \ufe0f"}],"has_more":false}`,
			map[string]string{"proj_a": "Alpha"},
		},
		{"wrong object", `{"data":[{"id":"proj_b","name":"Other","object":"organization.user"}],"has_more":false}`, nil},
		{"record error", `{"data":[{"id":"proj_b","name":"Other","error":{"code":"failed"}}],"has_more":false}`, nil},
		{"duplicate id", `{"data":[{"id":"proj_b","id":"proj_c","name":"Other"}],"has_more":false}`, nil},
		{"case variant", `{"data":[{"id":"proj_b","ID":"proj_c","name":"Other"}],"has_more":false}`, nil},
		{"duplicate name", `{"data":[{"id":"proj_b","name":"Other","name":"Beta"}],"has_more":false}`, nil},
		{"duplicate object", `{"data":[{"id":"proj_b","name":"Other","object":"organization.project","object":"organization.user"}],"has_more":false}`, nil},
		{"numeric name", `{"data":[{"id":"proj_b","name":3}],"has_more":false}`, nil},
		{"duplicate data", `{"data":[` + valid + `],"data":[],"has_more":false}`, nil},
		{"wrong page type", `{"object":"organization.user","data":[` + valid + `],"has_more":false}`, nil},
		{"page error", `{"data":[` + valid + `],"has_more":false,"error":{"code":"failed"}}`, nil},
		{"trailing error", `{"data":[` + valid + `],"has_more":false}{"error":{"code":"failed"}}`, nil},
		{"trailing garbage", `{"data":[` + valid + `],"has_more":false} incomplete`, nil},
		{"duplicate pagination", `{"data":[` + valid + `],"has_more":false,"has_more":true}`, nil},
		{"invalid pagination", `{"data":[` + valid + `],"has_more":0}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("after") == "" {
					w.Header().Set("Content-Type", "application/vnd.openai+json; charset=utf-8")
					_, _ = w.Write([]byte(first))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.last))
			}))
			defer s.Close()
			client := openai.NewClient(option.WithBaseURL(s.URL), option.WithUnsafeAllowHTTP(), option.WithAdminAPIKey("synthetic-admin"))
			got := ReportProjectNames(t.Context(), &cli.Command{}, client.Admin.Organization.Projects, nil, ids)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestReportProjectNamesRequireCompleteJSON(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		media  string
	}{
		{"wrong media type", http.StatusOK, "text/plain"},
		{"partial response", http.StatusPartialContent, "application/json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.media)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"data":[{"id":"proj_a","name":"Alpha"}],"has_more":false}`))
			}))
			defer s.Close()
			client := openai.NewClient(option.WithBaseURL(s.URL), option.WithUnsafeAllowHTTP(), option.WithAdminAPIKey("synthetic-admin"))
			got := ReportProjectNames(t.Context(), &cli.Command{}, client.Admin.Organization.Projects, nil, map[string]bool{"proj_a": true})
			require.Nil(t, got)
		})
	}
}
