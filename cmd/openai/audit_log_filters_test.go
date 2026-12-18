package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainAuditLogNestedFilters(t *testing.T) {
	for _, route := range []string{"admin audit-logs list", "admin organization audit-logs list", "admin:organization:audit-logs list"} {
		for _, tc := range []struct {
			flag, value, input string
			want               url.Values
		}{
			{"--effective-at.lt", "15", `{"effective_at":{"gte":10,"lt":20}}`, url.Values{"effective_at[gte]": {"10"}, "effective_at[lt]": {"15"}}},
			{"--effective-at.gte", "0", "effective_at: {gte: 10, lt: 20}", url.Values{"effective_at[gte]": {"0"}, "effective_at[lt]": {"20"}}},
			{"--effective-at", `{"lt":15}`, `{"effective_at":{"gte":10,"lt":20}}`, url.Values{"effective_at[lt]": {"15"}}},
			{"--effective-at.gt", "15", `{"effective_at":{"lte":"private-invalid"}}`, nil},
		} {
			t.Run(route+"/"+tc.flag, func(t *testing.T) {
				requests := make(chan url.Values, 2)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests <- r.URL.Query()
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
				}))
				defer server.Close()
				flags := append(strings.Fields(route), tc.flag, tc.value)
				env := []string{"OPENAI_ADMIN_KEY=synthetic-admin", "OPENAI_UNTRUSTED_STDIN=1"}
				got := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.input)), env, flags...)
				if tc.want == nil {
					require.Empty(t, requests)
					require.NotZero(t, got.code)
					require.NotContains(t, got.stderr, "private-invalid")
					return
				}
				require.Zero(t, got.code, got.stderr)
				require.Len(t, requests, 1)
				require.Equal(t, tc.want, <-requests)
			})
		}
	}
}
