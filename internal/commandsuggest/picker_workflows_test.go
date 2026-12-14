package commandsuggest

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func workflowPicker() *commandPicker {
	m := newCommandPicker([]Candidate{
		{Command: "openai models list", browseKey: "models list"},
		{Command: "openai org members invite alice@example.com --project production --dry-run", browseKey: "org members invite",
			Workflow: &Workflow{Title: "Invite a teammate", Requires: "Offline preview", Detail: "Review an invitation.", Order: 1}},
		{Command: "openai org costs report --period last-month", browseKey: "org costs report",
			Workflow: &Workflow{Title: "Report last month's spend", Requires: "Admin key", Detail: "Show costs."}},
	}, "Explore commands", ShowHelp)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

func TestWorkflowPickerBrowseAndSearch(t *testing.T) {
	m := workflowPicker()
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	clearQuery := tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	require.Equal(t, []int{0, 2, 1}, m.matches)
	view := ansi.Strip(m.View().Content)
	require.Contains(t, view, "› openai models list")
	require.Contains(t, view, "3 commands")
	require.Contains(t, view, "Tab workflows")
	require.NotContains(t, view, "Report last month's spend")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, IsRepeat: true})
	require.Equal(t, []int{0, 2, 1}, m.matches)
	m.Update(tea.PasteMsg{Content: "teammate"})
	require.Equal(t, []int{1}, m.matches, "workflow titles are searchable from both views")
	m.Update(tab)
	m.Update(clearQuery)
	require.Equal(t, []int{0, 2, 1}, m.matches)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tab)
	require.Equal(t, 0, m.selected)
	require.Equal(t, []int{2, 1}, m.matches)
	view = ansi.Strip(m.View().Content)
	require.Contains(t, view, "› Report last month's spend")
	require.Contains(t, view, "Tab all commands")
	require.Contains(t, view, m.candidates[2].Command)
	require.NotContains(t, view, "models list")
	m.Update(tab)
	require.Equal(t, []int{0, 2, 1}, m.matches)
	m.Update(tab)
	m.Update(tea.PasteMsg{Content: "models"})
	require.Equal(t, []int{0}, m.matches)
	m.Update(clearQuery)
	require.Equal(t, []int{2, 1}, m.matches)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, m.candidates[1], m.result)
}

func TestWorkflowPickerLayoutAndSetup(t *testing.T) {
	for _, size := range [][2]int{{40, 12}, {52, 15}, {82, 24}, {140, 40}} {
		for _, full := range []bool{false, true} {
			m := workflowPicker()
			m.fullScreen, m.color, m.backgroundKnown = full, full, full
			m.setupPrompt = "Update /tmp/synthetic/.zshrc"
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			catalog := ansi.Strip(m.View().Content)
			require.Contains(t, catalog, "Explore commands")
			require.Contains(t, catalog, "3 commands")
			require.Contains(t, catalog, "› openai models list")
			m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			view := ansi.Strip(m.View().Content)
			lines := strings.Split(view, "\n")
			require.LessOrEqual(t, len(lines), size[1])
			for _, line := range lines {
				require.LessOrEqual(t, ansi.StringWidth(line), size[0]-1, line)
			}
			for _, text := range []string{"› Invite a teammate", "Offline preview", "--dry-run", "Tab", "Esc cancels"} {
				require.Contains(t, view, text)
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
			m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
			require.Equal(t, view, ansi.Strip(m.View().Content))
			m.Update(tea.WindowSizeMsg{Width: 32, Height: 8})
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			require.False(t, m.done)
			m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
			require.True(t, m.done)
			require.Empty(t, m.result)
		}
	}
}

func TestTabLeavesRecentSuggestionsInShellOrder(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai org audit"}, {Command: "openai files list"}}, "Recent commands", FillPrompt)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	require.Equal(t, []int{0, 1}, m.matches)
	require.NotContains(t, ansi.Strip(m.View().Content), "Tab")
}

func TestPartialWorkflowTitlePreservesOtherMatches(t *testing.T) {
	workflow := Candidate{Command: "openai doctor --format json", Workflow: &Workflow{Title: "Check setup for a coding agent"}}
	route := Candidate{Command: "openai tasks list", path: "tasks list", Description: "List agent tasks"}
	catalog := []Candidate{workflow, route}
	require.Equal(t, []Candidate{route, workflow}, Search(catalog, "agent"))
	require.Equal(t, []Candidate{workflow}, Search(catalog, "coding agent"))
	require.Equal(t, []Candidate{workflow}, Search(catalog, workflow.Workflow.Title))
}
