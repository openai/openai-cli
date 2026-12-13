package listview

import (
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"strings"
	"testing"
)

func TestProjectTableProtectsIDAfterRelabeling(t *testing.T) {
	id := "proj_" + strings.Repeat("a", 40)
	items := []gjson.Result{gjson.Parse(`{"object":"organization.project","id":"` + id + `","name":"Demo","status":"active"}`)}
	projection, err := transform.ProjectListTable(t.Context(), "(resource) admin.organization.projects > (method) list", items)
	require.NoError(t, err)
	for _, headers := range [][]string{{"Name", "Status", "Project ID"}, {"ID", "ID", "Project ID"}} {
		projection.Headers = headers
		text, fits, err := RenderProjection(projection, 80, false, Style{})
		require.NoError(t, err)
		require.True(t, fits)
		require.Contains(t, text, id)
	}
}

func TestRenderListTablePage(t *testing.T) {
	items := []gjson.Result{gjson.Parse(`{"object":"batch","id":"batch_synthetic","status":"completed","created_at":1}`)}
	original := items[0].Raw
	content, supported, err := RenderTable(t.Context(), "(resource) batches > (method) list", items, 80, true, Style{})
	require.NoError(t, err)
	require.True(t, supported)
	require.Contains(t, content, "ID")
	require.Contains(t, content, "STATUS")
	require.Contains(t, content, "batch_synthetic")
	require.Equal(t, 1, strings.Count(content, clioutput.ResourceSummaryHint))
	require.Equal(t, original, items[0].Raw)
	// Rerendering reads only loaded values and cannot mutate their original JSON.
	_, supported, err = RenderTable(t.Context(), "(resource) batches > (method) list", items, 1, true, Style{})
	require.NoError(t, err)
	require.False(t, supported)
	require.Equal(t, original, items[0].Raw)
}

func TestRenderListTablePageEmptyAndUnsupported(t *testing.T) {
	content, supported, err := RenderTable(t.Context(), "(resource) files > (method) list", nil, 80, true, Style{})
	require.NoError(t, err)
	require.True(t, supported)
	require.Equal(t, "No results.\n", content)
	for _, op := range []string{"", "(resource) files > (method) retrieve", "(resource) images > (method) models", "(resource) models > (method) list"} {
		content, supported, err = RenderTable(t.Context(), op, nil, 80, true, Style{})
		require.NoError(t, err)
		require.False(t, supported)
		require.Empty(t, content)
	}
}

func TestSparseOverviewUsesTerminalWidth(t *testing.T) {
	const users = "(resource) admin.organization.users > (method) list"
	const user = `{"object":"organization.user","id":"user_abc","name":null,"email":null,"role":null,"added_at":1711471533,"created":1701111000,"is_service_account":true,"extra_flag":true}`
	items := []gjson.Result{gjson.Parse(user)}
	projection, err := transform.ProjectListTable(t.Context(), users, items)
	require.NoError(t, err)
	for _, width := range []int{80, 120, 240, 80, 12} {
		text, fits, err := RenderProjection(projection, width, false, Style{})
		require.NoError(t, err)
		if width == 12 {
			require.False(t, fits)
			continue
		}
		require.True(t, fits, "width %d", width)
		require.Contains(t, text, "user_abc")
		require.Equal(t, width == 240, strings.Contains(text, "EXTRA FLAG"), "width %d", width)
		if width != 240 {
			require.Regexp(t, `ID +NAME +EMAIL +ROLE`, text)
		}
	}
}

func TestListTableFallbackPreservesDetails(t *testing.T) {
	for _, tc := range []struct{ resource, row string }{
		{"admin.organization.users", `{"id":"u","role":"owner","user":{"object":"user","id":"u","banned":true,"enabled":false}}`},
		{"admin.organization.users", `{"id":"u","user":{"object":"user","id":"u","enabled":false},"extra_flag":true}`},
		{"admin.organization.users", `{"id":"u","user":{"object":"user","id":"u","banned":"true"},"revision":2}`},
		{"admin.organization.users", `{"id":"u","user":{"object":"user","id":"u","enabled":true,"enabled":false},"revision":2}`},
		{"admin.organization.users", `{"id":"u","user":{"object":"user","id":"u","warning":"review"},"revision":2}`},
		{"containers", `{"id":"c","name":null,"last_error":"preserve"}`},
		{"containers", `{"id":"c","name":null,"unfamiliar":{"reason":"preserve"}}`},
		{"future", `{"id":"f","description":"` + strings.Repeat("x", 150) + `"}`},
		{"containers", `{"id":"` + strings.Repeat("x", 150) + `","revision":2}`},
	} {
		for _, width := range []int{80, 120} {
			_, fits, err := RenderTable(t.Context(), "(resource) "+tc.resource+" > (method) list", []gjson.Result{gjson.Parse(tc.row)}, width, false, Style{})
			require.NoError(t, err)
			require.False(t, fits, "%s at %d", tc.row, width)
		}
	}
}
