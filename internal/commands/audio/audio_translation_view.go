package audio

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
)

type translationLayout struct {
	width, height               int
	framed, expanded, canResize bool
	title, muted, accent        lipgloss.Style
	frame                       lipgloss.Style
	divider                     string
}

func (m *terminalTranslationModel) translationFramed() bool {
	return m.width >= 60 && m.height >= 16
}

func (m *terminalTranslationModel) translationViewport(expanded bool) (width, height int) {
	width, height = max(1, m.width-4), m.height
	if m.translationFramed() {
		width, height = m.width-7, m.height-2
	}
	if m.form.languagesOpen {
		return min(36, width), height
	}
	compactWidth, compactHeight := min(72, width), min(18, height)
	if !m.started && m.form.settingsOpen {
		compactWidth, compactHeight = min(52, width), height
	}
	if !expanded {
		return compactWidth, compactHeight
	}
	if m.translationFramed() && (width != compactWidth || height != compactHeight) {
		width = m.width - 5 // Reserve the last terminal cell and four cells for the frame.
	}
	return width, height
}

func (m *terminalTranslationModel) reflowTranslation() {
	if m.transcript != nil {
		m.readTranscript()
	}
	if edit := m.form.editor; edit != nil {
		m.sizeTranslationEditor(edit)
	}
}

func (m *terminalTranslationModel) translationLayout() translationLayout {
	width, height := m.translationViewport(m.expanded)
	otherWidth, otherHeight := m.translationViewport(!m.expanded)
	layout := translationLayout{
		width: width, height: height, framed: m.translationFramed(), expanded: m.expanded,
		frame:     lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1),
		canResize: width != otherWidth || height != otherHeight,
	}
	layout.title, layout.muted, layout.accent = m.styles()
	fill, edge, secondary := "#E9EFFE", "#BAC4D8", "#657087"
	if m.dark {
		fill, edge, secondary = "#343D58", "#51566B", "#A4ACC2"
	}
	if m.color {
		layout.frame = layout.frame.BorderForeground(lipgloss.Color(edge))
	}
	if m.colorProfile == colorprofile.ANSI256 {
		// Avoid shifts in hue when the terminal maps the divider to indexed colors.
		fill, edge, secondary = "#EEEEEE", "#C6C6C6", "#767676"
		if m.dark {
			fill, edge, secondary = "#3A3A3A", "#585858", "#A8A8A8"
		}
	}
	layout.divider = cliterminal.SectionDivider(width, m.color && m.colorProfile >= colorprofile.ANSI256, fill, edge, secondary)
	return layout
}

func (m *terminalTranslationModel) styles() (lipgloss.Style, lipgloss.Style, lipgloss.Style) {
	title, muted, accent := lipgloss.NewStyle(), lipgloss.NewStyle(), lipgloss.NewStyle()
	if m.color {
		title = title.Bold(true)
		blue, secondary := "#3159BC", "#657087"
		if m.dark {
			blue, secondary = "#8AA8FF", "#A4ACC2"
		}
		muted = muted.Foreground(lipgloss.Color(secondary))
		accent = accent.Foreground(lipgloss.Color(blue))
	}
	return title, muted, accent
}

func (l translationLayout) heading(left, right string) string {
	if right == "" {
		return left
	}
	left = ansi.Truncate(left, l.width-ansi.StringWidth(right)-2, "…")
	return left + strings.Repeat(" ", l.width-ansi.StringWidth(left)-ansi.StringWidth(right)) + right
}

func (l translationLayout) footer(pairs ...[2]string) []string {
	var rows []string
	separator := l.muted.Render(" · ")
	var line string
	for i, pair := range pairs {
		label := pair[1]
		if i > 0 {
			label = l.muted.Render(label)
		}
		item := l.accent.Render(pair[0]) + " " + label
		if line != "" && ansi.StringWidth(line+separator+item) > l.width {
			rows = append(rows, line)
			line = ""
		}
		if line != "" {
			line += separator
		}
		line += item
	}
	if l.canResize {
		action := "full screen"
		if l.expanded {
			action = "compact"
		}
		toggle := l.accent.Render("Ctrl+L") + " " + l.muted.Render(action)
		gap := l.width - ansi.StringWidth(line) - ansi.StringWidth(toggle)
		if gap < 3 {
			return append(rows, line, toggle)
		}
		line += strings.Repeat(" ", gap) + toggle
	}
	return append(rows, line)
}

// Show the primary actions on one line. More keys stay available on demand.
func (m *terminalTranslationModel) shortcuts(l translationLayout, visible int, pairs ...[2]string) []string {
	if m.showKeys {
		var keys [][2]string
		for _, pair := range pairs {
			if pair[0] == "Esc" {
				if m.history == nil && m.transcript == nil {
					continue
				}
				pair[0] = "Q" // History and the reader also accept Q to go back.
			}
			keys = append(keys, pair)
		}
		return l.footer(append(keys, [2]string{"Esc", "close keys"})...)
	}
	l.canResize = false
	help := [2]string{"?", "keys"}
	if m.shortcutKeyIsText() {
		help[0] = "F1"
	}
	for count := min(visible, len(pairs)); count > 0; count-- {
		keys := append(pairs[:count:count], help)
		if rows := l.footer(keys...); len(rows) == 1 {
			return rows
		}
	}
	return l.footer(help)
}

func (m *terminalTranslationModel) shortcutKeyIsText() bool {
	return m.history == nil && m.transcript == nil && (m.form.editor != nil || m.canTypeFilePath())
}

func (l translationLayout) panel(rows, footer []string, cursor *tea.Cursor) tea.View {
	rows = rows[:min(len(rows), max(0, l.height-len(footer)))]
	for i, row := range rows {
		rows[i] = ansi.Truncate(row, l.width, "…")
		if l.framed {
			rows[i] += strings.Repeat(" ", l.width-ansi.StringWidth(rows[i]))
		}
	}
	content := strings.Join(rows, "\n")
	if l.framed {
		if l.expanded && l.canResize {
			l.frame = l.frame.Height(l.height + 2 - len(footer))
		}
		content = l.frame.Render(content)
	} else {
		if l.expanded && l.canResize {
			content += strings.Repeat("\n", max(0, l.height-len(rows)-len(footer)))
		}
		content = "  " + strings.ReplaceAll(content, "\n", "\n  ")
	}
	for _, row := range footer {
		content += "\n  " + ansi.Truncate(row, l.width, "…")
	}
	view := tea.NewView(content)
	if cursor != nil && cursor.Y < len(rows) {
		position := *cursor
		position.X += 2
		if l.framed {
			position.Y++
		}
		view.Cursor = &position
	}
	return view
}

func (m *terminalTranslationModel) translationUsable() bool { return m.width >= 40 && m.height >= 16 }

func (m *terminalTranslationModel) View() tea.View {
	if !m.translationUsable() {
		hint := "Resize to 40 × 16. Ctrl+C exits."
		if m.started && !m.finished {
			hint = "Resize to 40 × 16. Space stops; Ctrl+C exits."
		}
		return tea.NewView(ansi.Truncate(hint, max(1, m.width-1), "…"))
	}
	layout := m.translationLayout()
	switch {
	case m.transcript != nil:
		return m.transcriptView(layout)
	case m.history != nil:
		return m.translationHistoryView(layout)
	case !m.started:
		return m.setupView(layout)
	default:
		return m.resultView(layout)
	}
}
