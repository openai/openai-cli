package transform

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProjectListOverview(t *testing.T) {
	for _, tc := range []struct {
		operation, item string
		header, row     []string
	}{
		{"admin.organization.certificates > (method) list", `{"id":"cert_complete","name":"Demo","certificate_details":{"expires_at":1700000000},"active":true}`, []string{"ID", "NAME", "ACTIVE"}, []string{"cert_complete", "Demo", "true"}},
		{"admin.organization.projects.rate_limits > (method) list_rate_limits", `{"id":"rl_complete","model":"demo","max_requests_per_1_minute":20,"max_tokens_per_1_minute":null,"max_requests_per_1_day":99}`, []string{"ID", "MODEL", "REQ/MIN", "TOKENS/MIN"}, []string{"rl_complete", "demo", "20", "-"}},
		{"admin.organization.invites > (method) list", `{"id":"invite_complete","email":"member@example.test","role":"reader","status":"accepted","projects":[{"id":"proj_fixture","role":"owner"}]}`, []string{"ID", "EMAIL", "ROLE", "STATUS"}, []string{"invite_complete", "member@example.test", "reader", "accepted"}},
		{"admin.organization.projects.spend_alerts > (method) list", `{"id":"alert_complete","threshold_amount":0,"currency":"USD","interval":"monthly","notification_channel":{"type":"email"}}`, []string{"ID", "THRESHOLD (CENTS)", "CURRENCY", "INTERVAL"}, []string{"alert_complete", "0", "USD", "monthly"}},
		{"admin.organization.spend_alerts > (method) list", `{"id":"alert_complete","threshold_amount":100000,"currency":"USD","interval":"month","notification_channel":{"type":"email"}}`, []string{"ID", "THRESHOLD (CENTS)", "CURRENCY", "INTERVAL"}, []string{"alert_complete", "100000", "USD", "month"}},
		{"containers > (method) list", `{"id":"cntr_complete","name":"Demo","status":"running","network_policy":{"type":"disabled"}}`, []string{"ID", "NAME", "STATUS"}, []string{"cntr_complete", "Demo", "running"}},
		{"containers.files > (method) list", `{"id":"cfile_complete","path":"/mnt/data/demo.txt","source":"user","bytes":0,"container_id":"cntr_fixture"}`, []string{"ID", "PATH", "SOURCE", "BYTES"}, []string{"cfile_complete", "/mnt/data/demo.txt", "user", "0"}},
		{"beta.chatkit.threads > (method) list", `{"id":"cthr_complete","title":"Demo","status":{"type":"active"},"user":"user_fixture"}`, []string{"ID", "TITLE", "STATUS"}, []string{"cthr_complete", "Demo", "active"}},
		{"beta.chatkit.threads > (method) list", `{"id":"cthr_complete","status":{"type":"closed","reason":"keep this detail"}}`, nil, nil},
		{"vector_stores.file_batches > (method) list_files", `{"id":"file_complete","status":"completed","vector_store_id":"vs_fixture","usage_bytes":2,"attributes":{"team":"demo"},"last_error":null}`, []string{"ID", "STATUS", "VECTOR STORE ID", "BYTES"}, []string{"file_complete", "completed", "vs_fixture", "2"}},
		{"videos > (method) list", `{"id":"video_complete","status":"failed","error":{"message":"keep this detail"}}`, nil, nil},
		{"vector_stores.files > (method) list", `{"id":"file_complete","status":"failed","last_error":{"message":"keep this detail"}}`, nil, nil},
		{"containers > (method) list", `{"id":"cntr_complete","name":"Demo","future_status":{"detail":"keep this detail"}}`, nil, nil},
	} {
		t.Run(tc.operation+"/"+tc.item, func(t *testing.T) {
			table, err := ProjectListTable(t.Context(), "(resource) "+tc.operation, []gjson.Result{gjson.Parse(tc.item)})
			require.NoError(t, err)
			require.Equal(t, tc.header, table.Headers)
			if tc.row != nil {
				require.Equal(t, [][]string{tc.row}, table.Rows)
				require.Zero(t, table.ProtectedColumn)
			}
		})
	}
}

func TestListOverviewSparseRows(t *testing.T) {
	const users = "(resource) admin.organization.users > (method) list"
	full := gjson.Parse(`{"object":"organization.user","id":"user_first","name":"Avery","email":"avery@example.test","role":"owner","added_at":1}`)
	sparse := gjson.Parse(`{"object":"organization.user","id":"user_next","name":null,"email":null,"role":"reader","added_at":1,"revision":2}`)
	nested := gjson.Parse(`{"object":"organization.user","id":"user_last","added_at":1,"projects":{"object":"list","data":[]}}`)
	for _, items := range [][]gjson.Result{{sparse}, {sparse, full, nested}, {nested, full, sparse}} {
		table, err := ProjectListTable(t.Context(), users, items)
		require.NoError(t, err)
		require.Equal(t, []string{"ID", "NAME", "EMAIL", "ROLE"}, table.Headers)
		require.Contains(t, table.Rows, []string{"user_next", "-", "-", "reader"})
		require.False(t, table.FullValues)
	}
	for _, name := range []string{`null`, `""`, `"  "`} {
		item := gjson.Parse(`{"id":"cntr_id","name":` + name + `,"new_field":"preserve"}`)
		table, err := ProjectListTable(t.Context(), "(resource) containers > (method) list", []gjson.Result{item})
		require.NoError(t, err)
		require.Contains(t, table.Headers, "NEW FIELD")
		require.Contains(t, table.Rows[0], "preserve")
	}
}

func TestAlertRuleOverviewKeepsDiagnostics(t *testing.T) {
	const operation = "(resource) admin.organization.health.alert_rules > (method) list"
	const rule = `{"object":"health.alert_rule","id":"rule_id","enabled":false,"version":0,"condition":{"type":"prompt_cache_hit_rate","threshold":0.2},"filters":{"models":[]},"notifications":{"webhook":{"enabled":true},"email":{"enabled":false}}}`
	table, err := ProjectListTable(t.Context(), operation, []gjson.Result{gjson.Parse(rule)})
	require.NoError(t, err)
	require.Equal(t, [][]string{{"rule_id", "-", "false", "0"}}, table.Rows)
	for _, field := range []string{"condition", "filters", "notifications", "email", "webhook"} {
		prefix := `"` + field + `":{`
		broken := strings.Replace(rule, prefix, prefix+`"error":"preserve",`, 1)
		require.True(t, gjson.Valid(broken))
		page, err := ProjectListTable(t.Context(), operation, []gjson.Result{gjson.Parse(rule), gjson.Parse(broken)})
		require.NoError(t, err)
		require.Empty(t, page.Headers, field)
	}
}
