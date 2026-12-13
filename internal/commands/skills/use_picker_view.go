package skills

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/forminput"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminal"
)

const fieldWidth = 8 // Search, Skill and Task share one value column.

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
	dim := lipgloss.NewStyle()
	fill, muted, border := "#E9EFFE", "#657087", "#BAC4D8"
	if m.color && m.known {
		accent := "#3159BC"
		if m.dark {
			accent, fill, muted, border = "#8AA8FF", "#343D58", "#A4ACC2", "#51566B"
		}
		highlight = highlight.Foreground(lipgloss.Color(accent))
		key = key.Foreground(lipgloss.Color(accent))
		dim = dim.Foreground(lipgloss.Color(muted))
		panel = panel.BorderForeground(lipgloss.Color(border))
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
	// Inset the rule to the text edges, as in the Batch and Tokenizer panels.
	divide := func() {
		if frame {
			gradient := m.trueColor && m.known
			line := terminal.SectionDivider(inner, gradient, fill, border, muted)
			if m.color && m.known && !gradient {
				line = lipgloss.NewStyle().Foreground(lipgloss.Color(border)).Render(line)
			}
			rows = append(rows, line)
		}
	}
	label := func(s string) string { return fmt.Sprintf("%-*s", fieldWidth, s) }
	var cursor *tea.Cursor
	field := func(name, hint string, editor forminput.Editor) {
		text, column := pickerInput(editor, inner-fieldWidth)
		if len(editor.Text) == 0 {
			text = dim.Render(ansi.Truncate(hint, inner-fieldWidth, "…"))
		}
		x, y := fieldWidth+column, len(rows)
		if frame {
			x, y = x+2, y+1
		}
		cursor = tea.NewCursor(x, y)
		cursor.Shape, cursor.Blink = tea.CursorBar, true
		rows = append(rows, key.Render(label(name))+text)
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
		field("Search", "Name or skill ID", m.search)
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
		if desc == "" && count == "" {
			detail = ""
		}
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
		rows = append(rows, dim.Render(label("Skill"))+ansi.Truncate(readable.InlineText(skill.Name), inner-fieldWidth, "…"))
		divide()
		// Version numbers and tags share columns even on untagged rows.
		numberWidth := min(inner, max(2, 1+len(skill.LatestVersion)))
		tagWidth := len("default")
		if skill.DefaultVersion == skill.LatestVersion {
			tagWidth = len("default/latest")
		}
		choices(m.version, len(m.versions), "", func(i int) (string, string) {
			v := m.versions[i].Version
			number, tag := "v"+readable.InlineText(v), ""
			switch {
			case v == skill.DefaultVersion && v == skill.LatestVersion:
				tag = "default/latest"
			case v == skill.DefaultVersion:
				tag = "default"
			case v == skill.LatestVersion:
				tag = "latest"
			}
			line := number
			if tag != "" {
				line += strings.Repeat(" ", max(2, numberWidth-ansi.StringWidth(number)+2)) + tag
			}
			descColumn := numberWidth + tagWidth + 4
			room := inner - 2 - descColumn
			if room < 2 || ansi.StringWidth(line) > descColumn-2 {
				return ansi.Truncate(line, inner-2, "…"), ""
			}
			desc := readable.InlineText(m.versions[i].Description)
			return line, strings.Repeat(" ", descColumn-ansi.StringWidth(line)) + ansi.Truncate(desc, room, "…")
		})
	case enterTask, reviewTask:
		v := &m.versions[m.version]
		name := m.selectedName()
		version := "v" + readable.InlineText(v.Version)
		name = readable.InlineText(name)
		nameRoom := inner - fieldWidth - ansi.StringWidth(version) - 2
		summary := dim.Render(label("Skill")) + ansi.Truncate(name, max(0, nameRoom), "…") + "  " + version
		if nameRoom < 1 {
			summary = clip(version)
		}
		if m.step == enterTask {
			rows = append(rows, summary)
			divide()
			field("Task", "What should the model do?", m.task)
			hint := "The CLI asks the model to read this skill."
			if m.reviewHint {
				hint = "Press Tab to review your task."
			}
			for _, line := range strings.Split(ansi.Wrap(hint, inner-fieldWidth, ""), "\n") {
				rows = append(rows, dim.Render(label("")+line))
			}
			break
		}
		id := readable.InlineText(m.skill().ID)
		details := pickerColumns(summary, dim.Render(id), inner)
		if ansi.StringWidth(summary)+ansi.StringWidth(id)+2 > inner {
			id = ansi.Hardwrap(id, inner-fieldWidth, false)
			details = summary + "\n" + dim.Render(label("ID")+strings.ReplaceAll(id, "\n", "\n"+label("")))
		}
		task := ansi.Wrap(readable.InlineText(string(m.task.Text)), inner-fieldWidth, "")
		lines := strings.Split(details+"\n"+key.Render(label("Task"))+strings.ReplaceAll(task, "\n", "\n"+label("")), "\n")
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
			choice = " No   " + highlight.Render("[Yes]")
		}
		rows = append(rows, "Send request?  "+choice)
	}
	body := strings.Join(rows, "\n")
	if frame {
		body = panel.Width(width).Render(body)
	}
	view := tea.NewView(body + "\n" + strings.Repeat(" ", (width-inner)/2) + m.controls(inner, key, dim))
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
		bindings = []string{"Tab review", "Esc back"}
	case reviewTask:
		action := "Enter cancel"
		if m.yes {
			action = "Enter send"
		}
		bindings = []string{"←→ choose", action, "Esc back"}
		if width < 32 {
			bindings[0] = "←→ pick"
		}
	}
	for i, binding := range bindings {
		k, label, _ := strings.Cut(binding, " ")
		bindings[i] = key.Render(k) + dim.Render(" "+label)
	}
	line := strings.Join(bindings, dim.Render(" · "))
	if ansi.StringWidth(line) > width {
		line = strings.Join(bindings, " ")
	}
	toggle := " expand"
	if m.expanded {
		toggle = " compact"
	}
	right := key.Render("Ctrl+G") + dim.Render(toggle)
	if ansi.StringWidth(line)+ansi.StringWidth(right)+2 > width {
		right = ""
	}
	return pickerColumns(line, right, width)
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
