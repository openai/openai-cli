package transform

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const adminAPIKeysListOperation = "(resource) admin.organization.admin_api_keys > (method) list"

func TestAdminAPIKeyTableProjectsNormalRecords(t *testing.T) {
	items := []gjson.Result{
		gjson.Parse(`{"object":"organization.admin_api_key","id":"key_fixture_001","name":"First key","redacted_value":"synthetic-****************-tail","created_at":1781135168,"expires_at":null,"last_used_at":0,"owner":{"object":"organization.user","type":"user","name":"Synthetic owner","id":"user_fixture","role":"owner","created_at":1781135168}}`),
		gjson.Parse(`{"object":"organization.admin_api_key","id":"key_fixture_002","name":null,"redact\u0065d_value":"synthetic-****************-tail","owner":{"id":"user_fixture"}}`),
		gjson.Parse(`{"object":"organization.admin_api_key","id":"key_fixture_003","name":"","redacted_value":null,"owner":null}`),
		gjson.Parse(`{"object":"organization.admin_api_key","id":"key_fixture_004","name":"Automation","redacted_value":"synthetic-preview","owner":{"type":"service_account","object":"organization.service_account","id":"sa_fixture","name":"CI bot","role":"member","created_at":1700000000}}`),
	}
	table, err := ProjectListTable(t.Context(), adminAPIKeysListOperation, items)
	require.NoError(t, err)
	require.Equal(t, []string{"NAME", "OWNER", "MASKED KEY", "ADMIN KEY ID"}, table.Headers)
	require.Equal(t, 3, table.ProtectedColumn)
	require.Equal(t, [][]string{
		{"First key", "Synthetic owner", "[redacted]", "key_fixture_001"},
		{"-", "user_fixture", "[redacted]", "key_fixture_002"},
		{"-", "-", "-", "key_fixture_003"},
		{"Automation", "CI bot", "[redacted]", "key_fixture_004"},
	}, table.Rows)
	require.Equal(t, "synthetic-****************-tail", items[0].Get("redacted_value").Str)
}

func TestAdminAPIKeyTableFallsBackForUnfamiliarRecords(t *testing.T) {
	const prefix = `{"object":"organization.admin_api_key","id":"key_fixture_001","redacted_value":"synthetic-*****"`
	supported := gjson.Parse(prefix + `}`)
	for _, raw := range []string{
		prefix + `,"created_at":1.5}`,
		prefix + `,"future":{"detail":"preserve"}}`,
		prefix + `,"redact\u0065d_value":"unexpected duplicate"}`,
		prefix + `,"owner":{"name":"Owner","email":"synthetic@example.invalid"}}`,
		prefix + `,"owner":{"name":"Owner","nam\u0065":"Duplicate"}}`,
		prefix + `,"value":"synthetic-secret"}`,
		prefix,
		`["synthetic-secret"]`,
	} {
		table, err := ProjectListTable(t.Context(), adminAPIKeysListOperation, []gjson.Result{supported, gjson.Parse(raw)})
		require.NoError(t, err, raw)
		require.Empty(t, table.Headers, raw)
		require.Empty(t, table.Rows, raw)
	}
}

func TestAdminAPIKeyLabelsUseShortMaskOnlyForList(t *testing.T) {
	const raw = `{"redact\u0065d_value":"synthetic-***","redacted_value":{"unexpected":"synthetic-other"},"value":"synthetic-secret","api_key":{"value":"synthetic-nested"}}`
	item := gjson.Parse(raw)
	got, masked, err := ProjectKeyInventory(t.Context(), item, Route{adminAPIKeysListOperation, OutputPageItem}, false)
	require.NoError(t, err)
	require.True(t, masked)
	require.Equal(t, 4, strings.Count(got.Raw, "[redacted]"))
	require.NotContains(t, got.Raw, "synthetic-")
	require.Equal(t, raw, item.Raw)
	got, _, err = ProjectKeyInventory(t.Context(), item, Route{"(resource) admin.organization.admin_api_keys > (method) retrieve", OutputResponse}, false)
	require.NoError(t, err)
	require.Equal(t, "synthetic-***", got.Get("redacted_value").Str)
	require.NotContains(t, got.Raw, "synthetic-secret")
}

func TestProjectKeyTableKeepsUnfamiliarOwnersInDetail(t *testing.T) {
	const op = "(resource) admin.organization.projects.api_keys > (method) list"
	for _, owner := range []string{
		`{"type":"user","user":{"name":"Avery"},"service_account":"unexpected"}`,
		`{"type":"user","user":{"name":"Avery","extra":"keep"} }`,
		`{"type":"user","user":{"name":"Avery","id":"old","id":"new"}}`,
		`{"type":"service_account","service_account":{}}`,
		`{"type":"future","future":{"name":"keep"}}`,
	} {
		item := gjson.Parse(`{"object":"organization.project.api_key","id":"key_demo","owner":` + owner + `}`)
		table, err := ProjectListTable(t.Context(), op, []gjson.Result{item})
		require.NoError(t, err)
		require.Empty(t, table.Headers, owner)
	}
}

func TestProjectKeyTableLifecycle(t *testing.T) {
	const op = "(resource) admin.organization.projects.api_keys > (method) list"
	first := gjson.Parse(`{"object":"organization.project.api_key","redacted_value":"fixture-preview","id":"key_fixture_001","name":"Key 1","created_at":1700000000,"expires_at":null,"last_used_at":null,"owner_project_access":"active","owner":{"type":"user","user":{"id":"owner_1","email":"demo@example.invalid","name":"Avery","created_at":1700000000,"role":"owner"}},"status":"active","deleted_at":null,"spend_limit":null}`)
	second := gjson.Parse(`{"object":"organization.project.api_key","redacted_value":"fixture-preview","id":"key_fixture_002","name":"Key 2","created_at":1700000000,"expires_at":1710000000,"last_used_at":null,"owner_project_access":"active","owner":{"type":"service_account","service_account":{"id":"owner_2","name":"CI bot","created_at":1700000000,"role":"member"}},"status":"inactive","deleted_at":null}`)
	old := gjson.Parse(`{"object":"organization.project.api_key","id":"old"}`)

	table, err := ProjectListTable(t.Context(), op, []gjson.Result{old, first, second})
	require.NoError(t, err)
	require.Equal(t, []string{"NAME", "OWNER", "MASKED KEY", "KEY STATUS", "KEY ID"}, table.Headers)
	require.Equal(t, 4, table.ProtectedColumn)
	require.Equal(t, [][]string{
		{"-", "-", "-", "-", "old"},
		{"Key 1", "Avery", "[redacted]", "active", "key_fixture_001"},
		{"Key 2", "CI bot", "[redacted]", "inactive", "key_fixture_002"},
	}, table.Rows)
	require.Equal(t, "active", second.Get("owner_project_access").Str)
	require.Equal(t, "fixture-preview", second.Get("redacted_value").Str)

	for _, extra := range []string{
		`"status":"active","owner_project_access":"inactive"`,
		`"owner_project_access":"inactive"`,
		`"status":"future"`,
		`"status":"active","enabled":false`,
		`"status":"active","blocked":true`,
		`"status":"active","access_state":"denied"`,
		`"status":"active","last_error":"retain this"`,
		`"revision":1,"revision":2`,
		`"status":null`,
		`"status":"active","status":"inactive"`,
		`"status":"inactive","deleted_at":1710000000`,
		`"status":"active","spend_limit":{"currency":"USD","threshold_amount":1000,"interval":"month","enforcement":{"status":"inactive"}}`,
		`"status":"active","future":{"detail":"preserve"}`,
	} {
		unfamiliar := gjson.Parse(strings.TrimSuffix(old.Raw, "}") + "," + extra + "}")
		full, err := ProjectListTable(t.Context(), op, []gjson.Result{first, unfamiliar})
		require.NoError(t, err)
		require.Empty(t, full.Headers, extra)
		require.Empty(t, full.Rows, extra)
	}
}
