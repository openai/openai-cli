package explore

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *guideForm) View() tea.View {
	if m.done {
		return tea.NewView("")
	}
	view := tea.NewView("")
	view.AltScreen = true
	if m.width < 40 || m.height < 12 {
		view.Content = ansi.Truncate("Resize to 40 × 12. Ctrl+C cancels.", max(0, m.width-1), "…")
		return view
	}
	width := m.width - 5
	var lines []string
	line := func(text string) { lines = append(lines, "  "+ansi.Truncate(text, width, "…")) }
	line("")
	if m.preview != "" {
		line("Review command · " + m.shell)
		line("")
		rows := m.previewLines()
		for _, row := range rows[m.offset:min(len(rows), m.offset+m.height-8)] {
			line(row)
		}
		line("")
		if m.offset < m.lastOffset() {
			line("↓ Read the rest before continuing")
		} else if !m.confirmable {
			line("Review the command above")
		} else {
			line("Enter print only · Ctrl+S run")
		}
		line("Esc edit · Ctrl+C cancel")
	} else {
		line("Guided input · " + m.title)
		line("")
		// Keep the selected flag visible while navigating long command definitions.
		count := min(m.height-10, len(m.fields))
		start := min(max(0, m.active-count/2), len(m.fields)-count)
		for i := start; i < start+count; i++ {
			entry := m.fields[i]
			prefix := "  "
			if i == m.active {
				prefix = "› "
			}
			label := prefix + entry.label()
			if entry.required {
				label += " *"
			}
			if i != m.active && len(entry.input.Text) > 0 {
				label += "  " + string(entry.input.Text)
			}
			line(label)
		}
		line("")
		field := m.fields[m.active]
		e := field.input
		before := string(e.Text[:e.Cursor])
		if n := ansi.StringWidth(before); n > width-4 {
			before = ansi.TruncateLeft(before, n-(width-5), "…")
		}
		view.Cursor = tea.NewCursor(4+ansi.StringWidth(before), len(lines))
		line("> " + before + string(e.Text[e.Cursor:]))
		if m.notice != "" {
			line(m.notice)
		} else {
			line(field.help)
		}
		hint := fmt.Sprintf("%d/%d · * required", m.active+1, len(m.fields))
		if len(field.choices) > 0 {
			hint = "Ctrl+T choices · " + strings.Join(field.choices, " · ")
		}
		if field.repeatable {
			hint = "Ctrl+N repeat · " + hint
		}
		line(hint)
		line("")
		line("Tab/Shift+Tab move · Ctrl+U clear")
		line("Ctrl+R review · Esc cancel")
	}
	view.Content = strings.Join(lines, "\n")
	return view
}
