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
	heading := lipgloss.NewStyle().Bold(m.color)
	highlight, key := heading, lipgloss.NewStyle().Bold(m.color && !m.known)
	dim, rule := lipgloss.NewStyle(), lipgloss.NewStyle()
	if m.color && m.known {
		accent, muted, border := "#3159BC", "#657087", "#BAC4D8"
		if m.dark {
			accent, muted, border = "#8AA8FF", "#A4ACC2", "#51566B"
		}
		highlight = highlight.Foreground(lipgloss.Color(accent))
		key = key.Foreground(lipgloss.Color(accent))
		dim = dim.Foreground(lipgloss.Color(muted))
		panel = panel.BorderForeground(lipgloss.Color(border))
		rule = rule.Foreground(lipgloss.Color(border))
	}
	frame := height >= 12
	inner := width
	if frame {
		inner -= 4
		height -= 2
	}
	clip := func(text string) string { return ansi.Truncate(text, inner, "…") }
	title := [...]string{"Choose a skill", "Choose a version", "Choose a version", "Describe the task", "Review request"}[m.step]
	step := [...]string{"1/4", "2/4", "2/4", "3/4", "4/4"}[m.step]
	rows := []string{pickerColumns(heading.Render(title), dim.Render(step), inner)}
	// Reserve a row only when the terminal has room for the frame.
	divider := -1
	divide := func() {
		if frame {
			divider = len(rows)
			rows = append(rows, "")
		}
	}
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
		rows = append(rows, key.Render(label)+text)
	}
	choices := func(selected, count int, detail string, label func(int) (string, string)) {
		maxRows := height - len(rows) - 1 // footer
		if detail != "" {
			maxRows--
		}
		first := max(0, min(selected-maxRows/2, count-maxRows))
		for i := first; i < min(first+maxRows, count); i++ {
			line, metadata := label(i)
			if i == selected {
				line = highlight.Render("› " + line)
			} else {
				line = "  " + line
			}
			rows = append(rows, line+dim.Render(metadata))
			if i == selected && detail != "" {
				rows = append(rows, dim.Render(detail))
			}
		}
	}
	switch m.step {
	case chooseSkill:
		field("Search  ", "Name or skill ID", m.search)
		divide()
		if len(m.matches) == 0 {
			rows = append(rows, "No matching skills.")
			break
		}
		count := ""
		if len(m.matches) > 1 {
			count = fmt.Sprintf("%d/%d", m.selected+1, len(m.matches))
		}
		desc := ansi.Truncate(readable.InlineText(m.skill().Description), inner-len(count)-4, "…")
		detail := pickerColumns("  "+desc, count, inner)
		choices(m.selected, len(m.matches), detail, func(i int) (string, string) {
			skill := &m.catalog[m.matches[i]]
			id := readable.InlineText(skill.ID)
			// Leave the identifying suffix visible even for a long skill name.
			if cells := ansi.StringWidth(id); cells > inner/2 {
				id = "…" + ansi.TruncateLeft(id, cells-inner/2+1, "")
			}
			room := inner - 2 - ansi.StringWidth(id)
			name := ansi.Truncate(readable.InlineText(skill.Name), room-2, "…")
			return name, strings.Repeat(" ", room-ansi.StringWidth(name)) + id
		})
	case loadVersions:
		rows = append(rows, "Loading versions…")
	case chooseVersion:
		skill := m.skill()
		rows = append(rows, clip(readable.InlineText(skill.Name)))
		divide()
		choices(m.version, len(m.versions), "", func(i int) (string, string) {
			v := m.versions[i].Version
			label := "v" + readable.InlineText(v)
			if v == skill.DefaultVersion {
				label += "   default"
			}
			if v == skill.LatestVersion {
				label += "   latest"
			}
			label = ansi.Truncate(label, inner-2, "…")
			gap := max(2, 16-ansi.StringWidth(label))
			room := inner - 2 - ansi.StringWidth(label) - gap
			if room < 4 {
				return label, ""
			}
			desc := readable.InlineText(m.versions[i].Description)
			return label, strings.Repeat(" ", gap) + ansi.Truncate(desc, room, "…")
		})
	case enterTask, reviewTask:
		v := &m.versions[m.version]
		name := v.Name
		if name == "" {
			name = m.skill().Name
		}
		summary := "v" + readable.InlineText(v.Version) + "   " + readable.InlineText(name)
		if m.step == enterTask {
			rows = append(rows, clip(summary))
			divide()
			field("Task  ", "What should the model do?", m.task)
			for _, line := range strings.Split(ansi.Wrap("The CLI asks the model to read this skill.", inner, ""), "\n") {
				rows = append(rows, dim.Render(line))
			}
			break
		}
		id := readable.InlineText(m.skill().ID)
		details := pickerColumns(summary, dim.Render(id), inner)
		if ansi.StringWidth(summary)+ansi.StringWidth(id)+2 > inner {
			details = clip(summary) + "\n" + dim.Render(ansi.Hardwrap(id, inner, false))
		}
		task := ansi.Wrap(readable.InlineText(string(m.task.Text)), inner-6, "")
		lines := strings.Split(details+"\n"+key.Render("Task  ")+strings.ReplaceAll(task, "\n", "\n      "), "\n")
		cost := strings.Split(ansi.Wrap("Model and Hosted Shell charges may apply.", inner, ""), "\n")
		limit := height - len(rows) - len(cost) - 2 // footer and confirmation
		if frame {
			limit--
		}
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
		divide()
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
		if divider >= 0 {
			lines := strings.Split(body, "\n")
			lines[divider+1] = rule.Render("├" + strings.Repeat("─", width-2) + "┤")
			body = strings.Join(lines, "\n")
		}
	}
	view := tea.NewView(body + "\n" + m.controls(width, key, dim))
	view.Cursor = cursor
	return view
}

func pickerColumns(left, right string, width int) string {
	if right == "" {
		return left
	}
	return left + strings.Repeat(" ", max(0, width-ansi.StringWidth(left)-ansi.StringWidth(right))) + right
}

func (m *usePicker) controls(width int, key, dim lipgloss.Style) string {
	bindings := []string{"↑↓ move", "Enter select", "Esc back"}
	switch m.step {
	case chooseSkill:
		bindings[2] = "Esc quit"
	case loadVersions:
		bindings = []string{"Esc back", "Ctrl+C quit"}
	case enterTask:
		bindings = []string{"Enter review", "Esc back"}
	case reviewTask:
		bindings = []string{"←→ choose", "Enter confirm", "Esc back"}
		if width < 40 {
			bindings[0] = "←→ pick"
		}
	}
	for i, binding := range bindings {
		k, label, _ := strings.Cut(binding, " ")
		bindings[i] = key.Render(k) + dim.Render(" "+label)
	}
	line := strings.Join(bindings, dim.Render(" · "))
	if ansi.StringWidth(line) > width-4 {
		line = strings.Join(bindings, " ")
	}
	if ansi.StringWidth(line) > width-4 {
		return line
	}
	toggle := " expand"
	if m.expanded {
		toggle = " compact"
	}
	right := key.Render("Ctrl+G") + dim.Render(toggle)
	if ansi.StringWidth(line)+ansi.StringWidth(right)+2 > width-4 {
		right = ""
	}
	return "  " + pickerColumns(line, right, width-4)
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
