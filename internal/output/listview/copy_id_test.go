package listview

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestListCopyRecordID(t *testing.T) {
	for _, tc := range []struct{ raw, field, want string }{
		{`{"name":"headphones","id":"vs_123"}`, "id", "vs_123"},
		{`{"id":"ft:gpt-4.1:team:custom:example"}`, "id", "ft:gpt-4.1:team:custom:example"},
		{`{"group_id":"group_123","project_id":"proj_123"}`, "group_id", "group_123"},
		{`{"owner":{"id":"nested"},"name":"fallback","project_id":"parent"}`, "id", ""},
		{`{"id":"one","\u0069d":"two"}`, "id", ""},
		{`{"id":12}`, "id", ""},
		{`{"id":"id\nnext"}`, "id", ""},
		{`{"id":"@local"}`, "id", ""},
		{`{"id":"--flag"}`, "id", ""},
		{`{"id":"a;echo"}`, "id", ""},
		{`{"id":"a\u001b[1m"}`, "id", ""},
	} {
		require.Equal(t, tc.want, recordID(gjson.Parse(tc.raw), tc.field), tc.raw)
	}
}

func TestListCopyTargetsMarkedRecord(t *testing.T) {
	t.Setenv("SSH_TTY", "/dev/synthetic-terminal")
	for _, pager := range []bool{false, true} {
		var out bytes.Buffer
		opts := viewerOptions(t, &out)
		opts.Pager, opts.IDField = pager, "id"
		m := New(opts, nil, func() {}, 96, 12)
		page := viewerPage("vs_first", "vs_second", "vs_third")
		page.More = !pager
		m.Update(listPageMessage{page: page})
		require.Contains(t, m.View().Content, "> vs_first")
		require.Nil(t, viewerPress(m, tea.KeyPressMsg{Code: tea.KeyDown}))
		m.Update(tea.WindowSizeMsg{Width: 85, Height: 10})
		require.Contains(t, m.View().Content, "> vs_second")
		require.Contains(t, m.View().Content, "c: copy ID")
		require.Empty(t, out.String())
		cmd := viewerKey(m, 'c')
		require.NotNil(t, cmd)
		require.Nil(t, viewerKey(m, 'c'))
		_, control := m.Update(cmd())
		expected := ansi.SetSystemClipboard("vs_second")
		if pager {
			require.NotNil(t, control)
			// The private terminal tests verify the OSC 52 bytes. Simulate
			// Tea's completion after it processes the raw write.
			require.NotNil(t, m.clipboard.stop)
			m.Update(copyResult{item: 1})
			require.Empty(t, out.String())
		} else {
			require.Nil(t, control)
			require.Equal(t, expected, out.String())
		}
		require.Contains(t, m.View().Content, "Copy requested")
		require.Nil(t, viewerKey(m, 'j'))
		require.Contains(t, m.View().Content, "> vs_third")
		require.NotContains(t, m.View().Content, "Copy requested")
		require.Nil(t, viewerKey(m, 'k'))
		require.Contains(t, m.View().Content, "> vs_second")
		viewerKey(m, 'q')
		require.NoError(t, m.Finish(nil, nil))
	}
}

func TestListCopyAfterMissingAndWrappedIDs(t *testing.T) {
	var out bytes.Buffer
	opts := viewerOptions(t, &out)
	opts.IDField, opts.Pager = "id", true
	opts.RenderRecordLabels = func(item gjson.Result, _ bool) (string, error) {
		return "ID: " + item.Get("id").Str, nil
	}
	m := New(opts, nil, func() {}, 24, 2)
	long := "vs_" + strings.Repeat("a", 60)
	m.Update(listPageMessage{page: viewerPage("", long)})
	require.Nil(t, viewerKey(m, 'c'))
	require.NotContains(t, m.View().Content, "copy ID")
	viewerKey(m, 'j')
	viewerKey(m, 'j')
	require.True(t, strings.HasPrefix(m.View().Content, "> a"))
	var copied string
	m.clipboard.write = func(_ context.Context, id string) copyResult {
		copied = id
		return copyResult{confirmed: true}
	}
	m.Update(viewerKey(m, 'c')())
	require.Equal(t, long, copied)
	m.Update(tea.WindowSizeMsg{Width: 3, Height: 2})
	require.Nil(t, viewerKey(m, 'c'))
	viewerKey(m, 'q')
	require.NoError(t, m.Finish(nil, nil))
}

func TestListCopyCompletionAndQuit(t *testing.T) {
	var out bytes.Buffer
	opts := viewerOptions(t, &out)
	opts.Pager, opts.IDField = true, "id"
	m := New(opts, nil, func() {}, 96, 10)
	m.Update(listPageMessage{page: viewerPage("vs_first", "vs_second")})
	m.clipboard.write = func(context.Context, string) copyResult { return copyResult{err: errors.New("private error")} }
	m.Update(viewerKey(m, 'c')())
	require.Contains(t, m.View().Content, "Copy failed")
	require.NotContains(t, m.View().Content, "private error")
	m.clipboard.write = func(context.Context, string) copyResult { return copyResult{confirmed: true} }
	m.Update(viewerKey(m, 'c')())
	require.Contains(t, m.View().Content, "ID copied")
	viewerKey(m, 'j')
	cmd := viewerKey(m, 'c')
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 1})
	m.Update(cmd())
	require.NotContains(t, m.View().Content, "ID copied")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	m.clipboard.write = func(ctx context.Context, _ string) copyResult {
		<-ctx.Done()
		return copyResult{err: ctx.Err()}
	}
	require.NotNil(t, viewerKey(m, 'c'))
	viewerPress(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	require.NoError(t, m.Finish(nil, nil))
}

func TestListCopyShortPreviewReturnsWithoutMarker(t *testing.T) {
	var out bytes.Buffer
	opts := viewerOptions(t, &out)
	opts.IDField = "id"
	m := New(opts, nil, func() {}, 11, 2)
	m.Update(listPageMessage{page: viewerPage("1234567890")})
	require.True(t, m.quitting)
	require.NoError(t, m.Finish(nil, nil))
	require.Equal(t, "1234567890\n", out.String())
}

func TestListCopyFollowsSelectionAcrossResize(t *testing.T) {
	var out bytes.Buffer
	opts := viewerOptions(t, &out)
	opts.Pager, opts.IDField = true, "id"
	m := New(opts, nil, func() {}, 96, 10)
	m.Update(listPageMessage{page: viewerPage("one", "two", "three", "four", "five", "six")})
	for range 3 {
		viewerKey(m, 'j')
	}
	require.Contains(t, m.View().Content, "> four")
	m.Update(tea.WindowSizeMsg{Width: 96, Height: 5})
	require.Contains(t, m.View().Content, "> four")
	viewerKey(m, 'j')
	require.Contains(t, m.View().Content, "> five")
	viewerKey(m, 'j')
	m.Update(tea.WindowSizeMsg{Width: 96, Height: 2})
	require.Contains(t, m.View().Content, "> six")
	var copied string
	m.clipboard.write = func(_ context.Context, id string) copyResult {
		copied = id
		return copyResult{confirmed: true}
	}
	m.Update(viewerKey(m, 'c')())
	require.Equal(t, "six", copied)
	viewerKey(m, 'q')
	require.NoError(t, m.Finish(nil, nil))
}
