package skills

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/stretchr/testify/require"
)

// Compare terminal cells, not bytes. Styling and wide text must not move a
// border, the edit cursor, or the controls used to confirm a paid request.
func TestUsePickerGeometry(t *testing.T) {
	for _, size := range [][2]int{{36, 10}, {36, 13}, {39, 14}, {52, 16}, {78, 20}, {120, 32}} {
		for _, color := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d/color=%t", size[0], size[1], color), func(t *testing.T) {
				m := testUsePicker(t)
				m.width, m.height = size[0], size[1]
				m.color, m.known, m.dark = color, true, true
				m.catalog[0].Name = "資料Z" + strings.Repeat("界", 50)
				m.catalog[0].ID = "skill_" + strings.Repeat("a", 54) + "_123"
				m.catalog[0].Description = strings.Repeat("e\u0301🌱", 60)
				m.Update(tea.PasteMsg{Content: "資料Z"})
				press(m, tea.KeyLeft)
				require.Contains(t, checkPickerFrame(t, m, true), "_123", "Keep the identifying end of a long skill ID visible")
				m.Update(press(m, tea.KeyEnter)())
				checkPickerFrame(t, m, false)
				press(m, tea.KeyEnter)
				m.Update(tea.PasteMsg{Content: strings.Repeat("界", 80) + "Z"})
				press(m, tea.KeyLeft)
				checkPickerFrame(t, m, true)
				press(m, tea.KeyTab)
				for _, expanded := range []bool{false, true, false} {
					m.expanded = expanded
					before := checkPickerFrame(t, m, false)
					for _, text := range []string{"Hosted Shell", "No", "[Yes]"} {
						require.Contains(t, before, text)
					}
					press(m, tea.KeyDown)
					after := checkPickerFrame(t, m, false)
					require.Equal(t, strings.Count(before, "\n"), strings.Count(after, "\n"))
					require.Contains(t, after, "[Yes]")
				}
			})
		}
	}
}

func TestUsePickerDescriptionsStayWithTheirChoices(t *testing.T) {
	m := testUsePicker(t)
	m.catalog[0].Description = "Review drafts"
	view := m.View().Content
	_, tail, found := strings.Cut(view, "› Drafts")
	require.True(t, found)
	beforeNext, _, found := strings.Cut(tail, "Meeting notes")
	require.True(t, found)
	require.Contains(t, beforeNext, "Review drafts")

	m.Update(press(m, tea.KeyEnter)())
	m.versions[0].Description = "Include owners"
	m.versions[1].Description = "Summarize notes"
	for range 2 {
		view = m.View().Content
		require.Regexp(t, "v2 +latest +Include owners", view)
		require.Regexp(t, "v1 +default +Summarize notes", view)
		press(m, tea.KeyUp)
	}
}

func TestUsePickerInsetRule(t *testing.T) {
	m := testUsePicker(t)
	m.color, m.known, m.dark, m.trueColor = true, true, true, true
	const cells = 72
	gradient := terminal.SectionDivider(cells, true, "#343D58", "#51566B", "#A4ACC2")
	require.Contains(t, m.View().Content, gradient)
	m.trueColor = false
	require.NotContains(t, m.View().Content, gradient)
	m.known, m.trueColor = false, true
	require.Contains(t, m.View().Content, strings.Repeat("─", cells))
}

func TestUsePickerAlignedColumns(t *testing.T) {
	m := testUsePicker(t)
	m.catalog[0].DefaultVersion, m.catalog[0].LatestVersion = "102", "102"
	m.Update(press(m, tea.KeyEnter)())
	m.versions[0].Version, m.versions[1].Version = "102", "9"
	m.versions[0].Description, m.versions[1].Description = "Owners", "Dates"
	m.width, m.height = 36, 13
	view := m.View().Content
	require.Contains(t, view, "default/latest")
	column := func(s, word string) int {
		t.Helper()
		before, _, found := strings.Cut(s, word)
		require.True(t, found, s)
		return ansi.StringWidth(before[strings.LastIndexByte(before, '\n')+1:])
	}
	require.Equal(t, column(view, "Owners"), column(view, "Dates"))
	m.width, m.height = 44, 14
	m.catalog[0].ID = "skill_example_project_42"
	press(m, tea.KeyEnter)
	m.Update(tea.PasteMsg{Content: "Summarize"})
	press(m, tea.KeyTab)
	view = m.View().Content
	require.Equal(t, column(view, "Drafts"), column(view, "Summarize"))
	require.Equal(t, column(view, "Drafts"), column(view, "skill_example_project_42"))
	settleReview(m)
	press(m, tea.KeyLeft)
	for _, word := range []string{"No", "Yes"} {
		require.Equal(t, column(view, word), column(m.View().Content, word))
	}
}

func checkPickerFrame(t *testing.T, m *usePicker, edit bool) string {
	t.Helper()
	v := m.View()
	plain := ansi.Strip(v.Content)
	if !m.color {
		require.Equal(t, plain, v.Content)
	} else {
		require.NotEqual(t, plain, v.Content)
	}
	lines := strings.Split(plain, "\n")
	require.Less(t, len(lines), m.height, plain)
	for _, line := range lines {
		require.Less(t, ansi.StringWidth(line), m.width, plain)
	}
	actionKey := "Enter"
	if m.step == enterTask {
		actionKey = "Tab"
	}
	for _, key := range []string{"Esc", actionKey} {
		require.Contains(t, plain, key)
	}
	top, bottom := -1, -1
	for i, line := range lines {
		if strings.HasPrefix(line, "╭") {
			top = i
		}
		if strings.HasPrefix(line, "╰") {
			bottom = i
		}
	}
	if m.width >= 78 && m.height >= 20 {
		require.NotEqual(t, -1, top, plain)
		require.Contains(t, plain, "Ctrl+G", plain)
	}
	if top >= 0 {
		require.Greater(t, bottom, top, plain)
		width := ansi.StringWidth(lines[top])
		require.True(t, strings.HasSuffix(lines[top], "╮") && strings.HasSuffix(lines[bottom], "╯"), plain)
		require.Equal(t, width, ansi.StringWidth(lines[bottom]), plain)
		require.Equal(t, 1, strings.Count(plain, "│ "+strings.Repeat("─", width-4)+" │"), plain)
		for _, line := range lines[top+1 : bottom] {
			require.Equal(t, width, ansi.StringWidth(line), plain)
			require.True(t, strings.HasPrefix(line, "│ ") && strings.HasSuffix(line, " │"), plain)
		}
		require.True(t, strings.HasPrefix(lines[bottom+1], "  "), plain)
		require.LessOrEqual(t, ansi.StringWidth(lines[bottom+1]), width-2, plain)
	}
	if edit {
		require.NotNil(t, v.Cursor)
		require.Less(t, v.Cursor.Y, len(lines))
		require.Equal(t, "Z", ansi.Cut(lines[v.Cursor.Y], v.Cursor.X, v.Cursor.X+1), plain)
	} else {
		require.Nil(t, v.Cursor)
	}
	return plain
}
