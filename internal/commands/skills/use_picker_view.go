package skills

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/forminput"
	"github.com/openai/openai-cli/internal/readable"
)

func (m *usePicker) fits() bool { return m.width >= 36 && m.height >= 10 }

func (m *usePicker) View() tea.View {
	if m.done {
		return tea.NewView("")
	}
	if !m.fits() {
		return tea.NewView(ansi.Truncate("Resize to 36 × 10. Ctrl+C cancels.", max(1, m.width-1), "…"))
	}
	width, height := m.width-2, m.height-1
	if !m.expanded {
		width, height = min(width, 76), min(height, 17)
	}
	panel := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	highlight := lipgloss.NewStyle().Bold(m.color)
	dim := lipgloss.NewStyle()
	if m.color && m.known {
		accent, muted, border := "#3159BC", "#657087", "#BAC4D8"
		if m.dark {
			accent, muted, border = "#8AA8FF", "#A4ACC2", "#51566B"
		}
		highlight = highlight.Foreground(lipgloss.Color(accent))
		dim = dim.Foreground(lipgloss.Color(muted))
		panel = panel.BorderForeground(lipgloss.Color(border))
	}
	frame := height >= 12
	inner := width
	if frame {
		inner -= 4
		height -= 2
	}
	controls := "↑↓ move   Enter select   Esc back"
	switch m.step {
	case chooseSkill:
		controls = "↑↓ move   Enter select   Esc quit"
	case loadVersions:
		controls = "Esc back   Ctrl+C quit"
	case enterTask:
		controls = "Enter review   Esc back"
	case reviewTask:
		controls = "←→ choose   Enter confirm   Esc back"
		if width < 38 {
			controls = "←→ pick  Enter confirm  Esc back"
		}
	}
	toggle := "Ctrl+G expand"
	if m.expanded {
		toggle = "Ctrl+G compact"
	}
	if space := width - ansi.StringWidth(controls) - len(toggle); space >= 3 {
		controls += strings.Repeat(" ", space) + toggle
	}
	clip := func(text string) string { return ansi.Truncate(text, inner, "…") }
	title := [...]string{"1/4   Choose a skill", "2/4   Choose a version", "2/4   Choose a version", "3/4   Describe the task", "4/4   Review request"}[m.step]
	rows := []string{highlight.Render(title)}
	var cursor *tea.Cursor
	field := func(label, hint string, editor forminput.Editor) {
		text, column := pickerInput(editor, inner-len(label))
		if len(editor.Text) == 0 {
			text = dim.Render(ansi.Truncate(hint, inner-len(label), "…"))
		}
		x, y := len(label)+column, len(rows)
		if frame {
			x, y = x+2, y+1
		}
		cursor = tea.NewCursor(x, y)
		cursor.Shape, cursor.Blink = tea.CursorBar, true
		rows = append(rows, highlight.Render(label)+text)
	}
	choices := func(selected, count int, label func(int) string) {
		maxRows := height - len(rows) - 2 // footer and selected detail
		first := max(0, min(selected-maxRows/2, count-maxRows))
		for i := first; i < min(first+maxRows, count); i++ {
			line := ansi.Truncate(label(i), inner-2, "…")
			if i == selected {
				rows = append(rows, highlight.Render("› "+line))
			} else {
				rows = append(rows, "  "+line)
			}
		}
	}
	switch m.step {
	case chooseSkill:
		field("Search  ", "Name or skill ID", m.search)
		if len(m.matches) == 0 {
			rows = append(rows, "No matching skills.")
			break
		}
		choices(m.selected, len(m.matches), func(i int) string {
			skill := &m.catalog[m.matches[i]]
			return readable.InlineText(skill.Name) + "   " + readable.InlineText(skill.ID)
		})
		rows = append(rows, dim.Render(clip(fmt.Sprintf("%d/%d   %s", m.selected+1, len(m.matches), readable.InlineText(m.skill().Description)))))
	case loadVersions:
		rows = append(rows, "Loading versions…")
	case chooseVersion:
		skill := m.skill()
		rows = append(rows, clip(readable.InlineText(skill.Name)))
		choices(m.version, len(m.versions), func(i int) string {
			v := m.versions[i].Version
			label := "v" + readable.InlineText(v)
			if v == skill.DefaultVersion {
				label += "   default"
			}
			if v == skill.LatestVersion {
				label += "   latest"
			}
			return label
		})
		rows = append(rows, dim.Render(clip(readable.InlineText(m.versions[m.version].Description))))
	case enterTask, reviewTask:
		v := &m.versions[m.version]
		name := v.Name
		if name == "" {
			name = m.skill().Name
		}
		summary := "v" + readable.InlineText(v.Version) + "   " + readable.InlineText(name)
		if m.step == enterTask {
			rows = append(rows, clip(summary))
			for _, line := range strings.Split(ansi.Wrap("The CLI asks the model to read this skill.", inner, ""), "\n") {
				rows = append(rows, dim.Render(line))
			}
			field("Task  ", "What should the model do?", m.task)
			break
		}
		details := clip(summary) + "\n" + readable.InlineText(m.skill().ID) + "\nTask   " + readable.InlineText(string(m.task.Text))
		lines := strings.Split(ansi.Hardwrap(details, inner, false), "\n")
		cost := strings.Split(ansi.Wrap("Model and Hosted Shell charges may apply.", inner, ""), "\n")
		limit := height - len(rows) - len(cost) - 2 // footer and confirmation
		scroll := len(lines) > limit
		if scroll {
			limit--
		}
		m.offset = min(m.offset, max(0, len(lines)-limit))
		end := min(len(lines), m.offset+limit)
		rows = append(rows, lines[m.offset:end]...)
		if scroll {
			rows = append(rows, dim.Render(fmt.Sprintf("↑↓ scroll   %d–%d/%d", m.offset+1, end, len(lines))))
		}
		rows = append(rows, cost...)
		choice := highlight.Render("[No]") + "   Yes"
		if m.yes {
			choice = " No    " + highlight.Render("[Yes]")
		}
		rows = append(rows, "Send request?   "+choice)
	}
	body := strings.Join(rows, "\n")
	if frame {
		body = panel.Width(width).Render(body)
	}
	view := tea.NewView(body + "\n" + dim.Render(controls))
	view.Cursor = cursor
	return view
}

// Keep the edit cursor in view without changing the literal request text.
func pickerInput(e forminput.Editor, width int) (string, int) {
	left := readable.InlineText(string(e.Text[:e.Cursor]))
	right := readable.InlineText(string(e.Text[e.Cursor:]))
	if size := ansi.StringWidth(left); size >= width {
		cut := size - width + 2
		tail := ansi.TruncateLeft(left, cut, "")
		for ansi.StringWidth(tail) > width-2 {
			cut++
			tail = ansi.TruncateLeft(left, cut, "")
		}
		left = "…" + tail
	}
	column := ansi.StringWidth(left)
	return left + ansi.Truncate(right, width-column, "…"), column
}
