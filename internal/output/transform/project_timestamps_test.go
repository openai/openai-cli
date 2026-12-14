package transform

import (
	"context"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/readable"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProjectRecordTimestampsUsesKnownPaths(t *testing.T) {
	route := Route{"(resource) admin.organization.admin_api_keys > (method) retrieve", OutputResponse}
	raw := `{"object":"organization.admin_api_key","created_at":0,"owner":{"created_at":-1,"counter":9007199254740993},"metadata":{"created_at":0},"expires_at":null,"unrelated":1781135168}`
	record := gjson.Parse(raw)
	got, err := ProjectRecordTimestamps(t.Context(), record, record, route)
	require.NoError(t, err)
	require.Equal(t, readable.LocalTimestamp(time.Unix(0, 0)), got.Get("created_at").Str)
	require.Equal(t, readable.LocalTimestamp(time.Unix(-1, 0)), got.Get("owner.created_at").Str)
	require.Equal(t, "9007199254740993", got.Get("owner.counter").Raw)
	require.Equal(t, "0", got.Get("metadata.created_at").Raw)
	require.Equal(t, "null", got.Get("expires_at").Raw)
	require.Equal(t, "1781135168", got.Get("unrelated").Raw)
	require.Equal(t, raw, record.Raw)

	wrongRoute := Route{"(resource) moderations > (method) create", OutputResponse}
	got, err = ProjectRecordTimestamps(t.Context(), record, record, wrongRoute)
	require.NoError(t, err)
	require.Equal(t, raw, got.Raw)
}

func TestProjectRecordTimestampsPreservesAmbiguousValues(t *testing.T) {
	route := Route{"(resource) files > (method) retrieve", OutputResponse}
	for _, raw := range []string{
		`{"object":"file","created_at":0,"created_at":1}`,
		`{"object":"file","object":"response","created_at":0}`,
		`{"object":"file","created_at":253402300800,"expires_at":-62167219201}`,
		`{"object":"file","created_at":9e9,"expires_at":1.5}`,
		`{"object":"file","created_at":1781135168`,
	} {
		record := gjson.Parse(raw)
		got, err := ProjectRecordTimestamps(t.Context(), record, record, route)
		require.NoError(t, err)
		require.Equal(t, raw, got.Raw)
	}
	response := gjson.Parse(`{"object":"response","created_at":1781135168.123456789,"completed_at":-0.5}`)
	got, err := ProjectRecordTimestamps(t.Context(), response, response, Route{"(resource) responses > (method) create", OutputResponse})
	require.NoError(t, err)
	require.Equal(t, readable.LocalTimestamp(time.Unix(1781135168, 123456789)), got.Get("created_at").Str)
	require.Equal(t, readable.LocalTimestamp(time.Unix(0, -500000000)), got.Get("completed_at").Str)
	response = gjson.Parse(`{"object":"response","created_at":1e-7,"completed_at":1.781135168123456789e9}`)
	got, err = ProjectRecordTimestamps(t.Context(), response, response, Route{"(resource) responses > (method) create", OutputResponse})
	require.NoError(t, err)
	require.Equal(t, readable.LocalTimestamp(time.Unix(0, 100)), got.Get("created_at").Str)
	require.Equal(t, readable.LocalTimestamp(time.Unix(1781135168, 123456789)), got.Get("completed_at").Str)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ProjectRecordTimestamps(ctx, response, response, route)
	require.ErrorIs(t, err, context.Canceled)
}

func TestProjectRecordTimestampsUsesAdditionalSchemas(t *testing.T) {
	for _, test := range []struct {
		operation, raw, path, object string
		kind                         OutputKind
	}{
		{"admin.organization.users.roles > (method) list", `{"created_at":0,"updated_at":1}`, "updated_at", "", OutputPageItem},
		{"admin.organization.groups > (method) retrieve", `{"created_at":1}`, "created_at", "", OutputResponse},
		{"beta.chatkit.sessions > (method) create", `{"object":"chatkit.session","expires_at":1}`, "expires_at", "chatkit.session", OutputResponse},
		{"beta.chatkit.threads > (method) retrieve", `{"object":"chatkit.thread","created_at":1}`, "created_at", "chatkit.thread", OutputResponse},
		{"beta.chatkit.threads > (method) list_items", `{"object":"chatkit.thread_item","created_at":1}`, "created_at", "chatkit.thread_item", OutputPageItem},
		{"uploads > (method) complete", `{"object":"upload","file":{"object":"file","expires_at":1}}`, "file.expires_at", "upload", OutputResponse},
		{"fine_tuning.jobs > (method) list_events", `{"object":"fine_tuning.job.event","created_at":1}`, "created_at", "fine_tuning.job.event", OutputPageItem},
		{"content_provenance_checks > (method) create", `{"object":"content_provenance_check","created_at":1}`, "created_at", "content_provenance_check", OutputResponse},
		{"safety.alerts > (method) retrieve", `{"object":"safety.alert","created_at":1}`, "created_at", "safety.alert", OutputResponse},
		{"safety.cases > (method) retrieve", `{"object":"safety.case","created_at":1}`, "created_at", "safety.case", OutputResponse},
		{"videos > (method) get_character", `{"created_at":1}`, "created_at", "", OutputResponse},
		{"realtime.client_secrets > (method) create", `{"session":{"type":"realtime","object":"realtime.session","expires_at":1}}`, "session.expires_at", "", OutputResponse},
	} {
		t.Run(test.operation, func(t *testing.T) {
			route := Route{"(resource) " + test.operation, test.kind}
			record := gjson.Parse(test.raw)
			got, err := ProjectRecordTimestamps(t.Context(), record, record, route)
			require.NoError(t, err)
			require.Equal(t, readable.LocalTimestamp(time.Unix(1, 0)), got.Get(test.path).Str)
			require.Equal(t, test.object, got.Get("object").Str)
		})
	}
}

func TestProjectRecordTimestampsUsesNestedUserDiscriminator(t *testing.T) {
	route := Route{"(resource) admin.organization.users > (method) retrieve", OutputResponse}
	record := gjson.Parse(`{"object":"organization.user","added_at":1,"user":{"object":"other","banned_at":1}}`)
	got, err := ProjectRecordTimestamps(t.Context(), record, record, route)
	require.NoError(t, err)
	require.Equal(t, readable.LocalTimestamp(time.Unix(1, 0)), got.Get("added_at").Str)
	require.Equal(t, "1", got.Get("user.banned_at").Raw)
}

func TestProjectRecordTimestampsPreservesAmbiguousSessionType(t *testing.T) {
	route := Route{"(resource) realtime.client_secrets > (method) create", OutputResponse}
	record := gjson.Parse(`{"expires_at":1,"session":{"type":"realtime","typ\u0065":"future","object":"realtime.session","expires_at":1}}`)
	got, err := ProjectRecordTimestamps(t.Context(), record, record, route)
	require.NoError(t, err)
	require.Equal(t, readable.LocalTimestamp(time.Unix(1, 0)), got.Get("expires_at").Str)
	require.Equal(t, "1", got.Get("session.expires_at").Raw)
}

func TestProjectRecordTimestampsUsesNestedFileDiscriminator(t *testing.T) {
	route := Route{"(resource) uploads > (method) complete", OutputResponse}
	record := gjson.Parse(`{"object":"upload","expires_at":1,"file":{"object":"other","expires_at":1}}`)
	got, err := ProjectRecordTimestamps(t.Context(), record, record, route)
	require.NoError(t, err)
	require.Equal(t, readable.LocalTimestamp(time.Unix(1, 0)), got.Get("expires_at").Str)
	require.Equal(t, "1", got.Get("file.expires_at").Raw)
}

func TestUserTableUsesLocalTimestamp(t *testing.T) {
	operation := "(resource) admin.organization.users > (method) list"
	// With no name, email or role, the dynamic table shows the timestamp and counter.
	raw := `{"object":"organization.user","id":"user_fixture","added_at":1781135168,"counter":9007199254740993}`
	table, err := ProjectRecordTable(t.Context(), operation, []gjson.Result{gjson.Parse(raw)})
	require.NoError(t, err)
	for i, column := range table.Headers {
		if column == "ADDED AT" {
			require.Equal(t, readable.LocalTimestamp(time.Unix(1781135168, 0)), table.Rows[0][i])
		}
	}
	require.Contains(t, table.Headers, "ADDED AT")
	require.Contains(t, table.Rows[0], "9007199254740993")
}

func testLocalTimestamp(t *testing.T, iso string) string {
	t.Helper()
	if iso == "" {
		return ""
	}
	stamp, err := time.Parse(time.RFC3339, iso)
	require.NoError(t, err)
	return readable.LocalTimestamp(stamp)
}
