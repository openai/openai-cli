package jsonview

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/help"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/tidwall/gjson"

	"github.com/stretchr/testify/require"
)

func TestExplorerOpenHighlightedRecord(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEnter}, {Code: tea.KeyRight}} {
		t.Run(key.String(), func(t *testing.T) {
			view, err := newTableView("", gjson.Parse(`[{"id":"first"},{"id":"second"}]`), false)
			require.NoError(t, err)
			viewer := &JSONViewer{stack: []JSONView{view}, help: help.New()}
			viewer.Update(tea.WindowSizeMsg{Width: 48, Height: 18})
			viewer.Update(tea.KeyPressMsg{Code: tea.KeyDown})

			_, cmd := viewer.Update(key)
			require.Nil(t, cmd)
			require.Equal(t, "[1]", viewer.current().GetPath())
			require.Equal(t, "second", viewer.current().GetData().Get("id").Str)

			viewer.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			require.Same(t, view, viewer.current())
			require.Equal(t, 1, view.table.Cursor())
			screen := ansi.Strip(viewer.View().Content)
			require.Contains(t, screen, "Enter/→ open")
			require.Contains(t, screen, "q quit")

			quit := explorerKey(viewer, "q")
			require.NotNil(t, quit)
			require.IsType(t, tea.QuitMsg{}, quit())
		})
	}
}

func TestExplorerOpenWithoutChild(t *testing.T) {
	for _, input := range []string{`[]`, `[42]`} {
		t.Run(input, func(t *testing.T) {
			view, err := newTableView("", gjson.Parse(input), false)
			require.NoError(t, err)
			viewer := &JSONViewer{stack: []JSONView{view}, help: help.New()}
			require.NotContains(t, ansi.Strip(viewer.View().Content), "Enter/→ open")
			for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEnter}, {Code: tea.KeyRight}} {
				_, cmd := viewer.Update(key)
				require.Nil(t, cmd)
				require.Same(t, view, viewer.current())
			}
		})
	}
}

func TestExplorerFooterFollowsSelection(t *testing.T) {
	view, err := newTableView("", gjson.Parse(`[{"name":"first"},{"name":"second","nested":{"id":1}}]`), false)
	require.NoError(t, err)
	viewer := &JSONViewer{stack: []JSONView{view}, help: help.New()}
	viewer.Update(tea.WindowSizeMsg{Width: 48, Height: 18})
	footer := func() string {
		screen := ansi.Strip(viewer.View().Content)
		return screen[strings.LastIndex(screen, "\n")+1:]
	}

	require.Equal(t, "Enter/→ open • q quit • ? keys", footer())
	viewer.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	viewer.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "← back • q quit • ? keys", footer())
	viewer.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	require.Equal(t, "Enter/→ open • ← back • q quit • ? keys", footer())
	viewer.Update(tea.WindowSizeMsg{Width: 24, Height: 18})
	require.Equal(t, "q quit • ? keys", footer())
	viewer.Update(tea.WindowSizeMsg{Width: 48, Height: 18})

	explorerKey(viewer, "?")
	screen := ansi.Strip(viewer.View().Content)
	require.Contains(t, screen, "print and exit")
	require.Contains(t, screen, "toggle raw JSON")
	viewer.Update(tea.WindowSizeMsg{Width: 22, Height: 18})
	screen = ansi.Strip(viewer.View().Content)
	require.Contains(t, screen, "Enter/→/l")
	require.Contains(t, screen, "?/Esc")
	viewer.Update(tea.WindowSizeMsg{Width: 48, Height: 18})
	viewer.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, "Enter/→ open • ← back • q quit • ? keys", footer())
	require.Equal(t, `{"id":1}`, viewer.getSelectedContent())
}

func TestNavigateForward_EmptyRowData(t *testing.T) {
	t.Parallel()

	// An empty JSON array produces a TableView with no rows.
	emptyArray := gjson.Parse("[]")
	view, err := newTableView("", emptyArray, false)
	require.NoError(t, err)

	viewer := &JSONViewer{
		stack: []JSONView{view},
		root:  "test",
		help:  help.New(),
	}

	// Should return without panicking despite the empty data set.
	model, cmd := viewer.navigateForward()
	require.Equal(t, model, viewer, "expected same viewer model returned")
	require.Nil(t, cmd)

	require.Equal(t, 1, len(viewer.stack), "expected stack length 1, got %d", len(viewer.stack))
}

func TestGetSelectedContent_EmptyRowData(t *testing.T) {
	t.Parallel()

	// A list endpoint with no results renders an empty array, and an empty object
	// is likewise possible; neither produces a row for the cursor to land on.
	for _, empty := range []string{"[]", "{}"} {
		t.Run(empty, func(t *testing.T) {
			t.Parallel()

			view, err := newTableView("", gjson.Parse(empty), false)
			require.NoError(t, err)

			viewer := &JSONViewer{
				stack: []JSONView{view},
				root:  "test",
				help:  help.New(),
			}

			// Pressing "p" should print the container rather than panicking.
			require.NotPanics(t, func() {
				viewer.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
			})
			require.Equal(t, empty, viewer.message)
		})
	}
}

type rawJSONItem struct {
	raw string
}

func (r rawJSONItem) RawJSON() string { return r.raw }

func TestMarshalItemsToJSONArray_WithHasRawJSON(t *testing.T) {
	t.Parallel()

	items := []any{
		rawJSONItem{raw: `{"id":1,"name":"alice"}`},
		rawJSONItem{raw: `{"id":2,"name":"bob"}`},
	}

	got, err := marshalItemsToJSONArray(items)
	require.NoError(t, err)
	require.JSONEq(t, `[{"id":1,"name":"alice"},{"id":2,"name":"bob"}]`, string(got))
}

func TestSanitizeTerminalStringEscapesControlSequences(t *testing.T) {
	t.Parallel()

	sample := "before\x1b]52;c;ZGF0YQ==\a\u009b31m\nafter\t"
	got := SanitizeTerminalString(sample)

	require.Equal(t, `before\u001b]52;c;ZGF0YQ==\u0007\u009b31m\nafter\t`, got)
	requireNoRawTerminalControls(t, got)
}

func TestSanitizeTerminalStringDoesNotAllocateForCleanInput(t *testing.T) {
	const input = "ordinary terminal output with unicode: café ☕"

	allocations := testing.AllocsPerRun(100, func() {
		_ = SanitizeTerminalString(input)
	})

	require.Zero(t, allocations)
	require.Equal(t, input, SanitizeTerminalString(input))
}

func TestSanitizeTerminalStringPreservesMalformedUTF8Behavior(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "invalid leading byte", input: string([]byte{0xff, 'a'}), want: "\ufffda"},
		{name: "invalid middle byte", input: string([]byte{'a', 0xff, 'b'}), want: "a\ufffdb"},
		{name: "invalid trailing byte", input: string([]byte{'a', 0xff}), want: "a\ufffd"},
		{name: "valid replacement rune", input: "a\ufffdb", want: "a\ufffdb"},
		{name: "invalid byte with escape", input: string([]byte{'a', 0xff, '\x1b'}), want: "a\ufffd\\u001b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, SanitizeTerminalString(tt.input))
		})
	}
}

func TestStaticDisplayEscapesDecodedStrings(t *testing.T) {
	t.Parallel()

	out := formatJSON(gjson.Parse(`{"\u001b]2;title\u0007":"\u001b]52;c;ZGF0YQ==\u0007"}`), 80)

	require.NotContains(t, out, "\x1b]52")
	require.NotContains(t, out, "\a")
	require.Contains(t, out, `\u001b]2;title\u0007`)
	require.Contains(t, out, `\u001b]52;c;ZGF0YQ==\u0007`)
}

func TestPrettyAndExploreDisplayDirectionalMarks(t *testing.T) {
	value := gjson.Parse(`{"key\u200e":"עברית\u200e"}`)
	pretty := formatJSON(value, 80)
	require.Contains(t, pretty, `key\u200e`)
	require.Contains(t, pretty, `עברית\u200e`)

	view, err := newTableView("", gjson.Parse("["+value.Raw+"]"), false)
	require.NoError(t, err)
	require.Equal(t, `key\u200e`, view.table.Columns()[0].Title)
	require.Equal(t, `עברית\u200e`, view.table.Rows()[0][0])
}

func TestExploreTableEscapesDecodedStringsAndKeys(t *testing.T) {
	t.Parallel()

	view, err := newTableView("", gjson.Parse(`[{"\u001b]2;title\u0007":"\u001b]52;c;sample\u0007"}]`), false)
	require.NoError(t, err)

	columns := view.table.Columns()
	rows := view.table.Rows()

	require.Len(t, columns, 1)
	require.Len(t, rows, 1)
	require.Equal(t, `\u001b]2;title\u0007`, columns[0].Title)
	require.Equal(t, `\u001b]52;c;sample\u0007`, rows[0][0])
	requireNoRawTerminalControls(t, columns[0].Title)
	requireNoRawTerminalControls(t, rows[0][0])
}

func TestExploreObjectPreviewEscapesDecodedStringsAndKeys(t *testing.T) {
	t.Parallel()

	got := formatValue(gjson.Parse(`{"\u001b]2;title\u0007":"\u001b]52;c;sample\u0007"}`), false)

	require.Equal(t, `{\u001b]2;title\u0007:"\u001b]52;c;sample\u0007"}`, got)
	requireNoRawTerminalControls(t, got)
}

func TestExploreTextViewEscapesDecodedString(t *testing.T) {
	t.Parallel()

	view, err := newTextView("", gjson.Parse(`"\u001b]52;c;sample\u0007"`))
	require.NoError(t, err)

	view.Resize(80, 24)
	out := view.View()

	require.Contains(t, out, `\u001b]52;c;sample\u0007`)
	requireNoRawTerminalControls(t, out)
}

func TestExploreSelectedStringEscapesDecodedString(t *testing.T) {
	t.Parallel()

	tableView, err := newTableView("", gjson.Parse(`["\u001b]52;c;sample\u0007"]`), false)
	require.NoError(t, err)

	viewer := &JSONViewer{
		stack: []JSONView{tableView},
		root:  "test",
		help:  help.New(),
	}
	got := viewer.getSelectedContent()

	require.Equal(t, `\u001b]52;c;sample\u0007`, got)
	requireNoRawTerminalControls(t, got)
}

func requireNoRawTerminalControls(t *testing.T, s string) {
	t.Helper()

	require.False(t, strings.ContainsFunc(s, func(r rune) bool {
		if r == '\n' {
			return false
		}
		return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
	}), "expected no raw terminal control characters in %q", s)
}

func TestMarshalItemsToJSONArray_WithoutHasRawJSON(t *testing.T) {
	t.Parallel()

	items := []any{
		map[string]any{"id": 1, "name": "alice"},
		map[string]any{"id": 2, "name": "bob"},
	}

	got, err := marshalItemsToJSONArray(items)
	require.NoError(t, err)
	require.JSONEq(t, `[{"id":1,"name":"alice"},{"id":2,"name":"bob"}]`, string(got))
}

func TestExplorerRawAndPrintPreserveJSONWithoutLiteralControls(t *testing.T) {
	const object = "{\"name\":\"a\u202eb\u009b日\",\"nested\":[\"c\u2066d\"]}"
	view, err := newTableView("", gjson.Parse("["+object+"]"), false)
	require.NoError(t, err)
	v := &JSONViewer{stack: []JSONView{view}, help: help.New()}
	v.resize(120, 24)
	explorerKey(v, "r")
	require.Contains(t, v.current().View(), "a\\u202eb\\u009b日")
	require.NotContains(t, v.current().View(), "\u2066")
	explorerKey(v, "p")
	require.Equal(t, EscapeTerminalJSON(object), v.message)
	require.JSONEq(t, object, v.message)
	require.Equal(t, object, view.rowData[0].Raw)
	text, err := newTextView("", gjson.Parse("\"a\u202eb\""))
	require.NoError(t, err)
	v.stack = []JSONView{text}
	require.Equal(t, "\"a\\u202eb\"", v.getSelectedContent())
}
