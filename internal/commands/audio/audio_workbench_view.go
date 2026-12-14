package audio

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/readable"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
)

func (m *audioWorkbench) framed() bool { return m.height >= 24 && m.width >= 60 }

const audioFormLabelWidth = 17

func (m *audioWorkbench) formLabelWidth() int {
	if m.studioLayout() {
		return len("Instructions")
	}
	if m.framed() {
		return audioFormLabelWidth
	}
	return 12
}

func (m *audioWorkbench) audioWidth() int {
	if m.framed() {
		return m.width - 3
	}
	return min(96, max(1, m.width-4))
}

func (m *audioWorkbench) audioHeight() int {
	if m.framed() {
		return m.height - 2
	}
	return max(1, m.height-1)
}

func (m *audioWorkbench) borderStyle() lipgloss.Style {
	s := lipgloss.NewStyle()
	if m.color {
		color := "#BAC4D8"
		if m.dark {
			color = "#51566B"
		}
		s = s.Foreground(lipgloss.Color(color))
	}
	return s
}

// A single tapered rule separates composing from listening.
func (m *audioWorkbench) listeningRule() string {
	fill, edge, secondary := "#E9EFFE", "#BAC4D8", "#657087"
	if m.dark {
		fill, edge, secondary = "#343D58", "#51566B", "#A4ACC2"
	}
	return "  " + cliterminal.SectionDivider(m.audioWidth()-4, m.color, fill, edge, secondary)
}

func (m *audioWorkbench) selected(text string, width int) string {
	text = ansi.Strip(ansi.Truncate(text, width, "…"))
	return audioSelectionStyle(m.color, m.dark).Render(text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text))))
}

func audioSelectionStyle(color, dark bool) lipgloss.Style {
	s := lipgloss.NewStyle()
	if color {
		fill, foreground := "#E9EFFE", "#20283B"
		if dark {
			fill, foreground = "#343D58", "#F2F4FA"
		}
		s = s.Background(lipgloss.Color(fill)).Foreground(lipgloss.Color(foreground)).Bold(true)
	}
	return s
}

func (m *audioWorkbench) accent() lipgloss.Style {
	s := lipgloss.NewStyle()
	if m.color {
		s = s.Bold(true)
		color := "#3159BC"
		if m.dark {
			color = "#8AA8FF"
		}
		s = s.Foreground(lipgloss.Color(color))
	}
	return s
}

func (m *audioWorkbench) strong() lipgloss.Style {
	s := m.primaryText()
	if m.color {
		s = s.Bold(true)
	}
	return s
}

func (m *audioWorkbench) primaryText() lipgloss.Style {
	s := lipgloss.NewStyle()
	if m.color {
		color := "#20283B"
		if m.dark {
			color = "#F2F4FA"
		}
		s = s.Foreground(lipgloss.Color(color))
	}
	return s
}

func (m *audioWorkbench) muted() lipgloss.Style {
	s := lipgloss.NewStyle()
	if m.color {
		color := "#657087"
		if m.dark {
			color = "#A4ACC2"
		}
		s = s.Foreground(lipgloss.Color(color))
	}
	return s
}

// Success belongs to completed playback, never a seek or retained recording.
func (m *audioWorkbench) playbackProgressStyle() lipgloss.Style {
	style := lipgloss.NewStyle()
	if m.color {
		color := "#236B43"
		if m.dark {
			color = "#8DC9A0"
		}
		style = style.Foreground(lipgloss.Color(color))
	}
	return style
}

func (m *audioWorkbench) warningStyle() lipgloss.Style {
	style := lipgloss.NewStyle()
	if m.color {
		color := "#885B14"
		if m.dark {
			color = "#E2BC79"
		}
		style = style.Foreground(lipgloss.Color(color))
	}
	return style
}

func (m *audioWorkbench) failureStyle() lipgloss.Style {
	return audioFailureStyle(m.color, m.dark)
}

func audioFailureStyle(enabled, dark bool) lipgloss.Style {
	style := lipgloss.NewStyle()
	if enabled {
		color := "#B23A3A"
		if dark {
			color = "#E59A9A"
		}
		style = style.Foreground(lipgloss.Color(color))
	}
	return style
}

func (m *audioWorkbench) label(text string, active bool) string {
	if !active {
		return "  " + text
	}
	text = ansi.Truncate(text, max(1, m.audioWidth()-2), "…")
	return m.accent().Render("› ") + text
}

func (m *audioWorkbench) choiceRow(text string, active bool, width int) string {
	if active && m.framed() {
		return m.selected("› "+text, width)
	}
	return m.label(text, active)
}

func (m *audioWorkbench) editorView(editor textarea.Model) string {
	style := textarea.Styles{}
	// Use the terminal foreground for editable text. Only the caret marks focus.
	style.Focused.Placeholder, style.Blurred.Placeholder = m.muted(), m.muted()
	style.Focused.Selection = m.accent().Underline(true)
	style.Blurred.Selection = style.Focused.Selection
	editor.SetStyles(style)
	return editor.View()
}

// Keep editor values in the same column as their inactive summaries.
func (m *audioWorkbench) inlineEditorRows(name string, editor textarea.Model, active bool, labelWidth int) []string {
	rows := strings.Split(m.editorView(editor), "\n")
	if !active {
		for i := range rows {
			rows[i] = readable.Text(ansi.Strip(rows[i]))
		}
	}
	label := fmt.Sprintf("%-*s", labelWidth, name)
	prefix := "  " + m.muted().Render(label)
	if active {
		prefix = m.selected("› "+name, 2+len(name)) + strings.Repeat(" ", max(0, labelWidth-len(name)))
	}
	rows[0] = prefix + " " + rows[0]
	for i := 1; i < len(rows); i++ {
		rows[i] = strings.Repeat(" ", labelWidth+3) + rows[i]
	}
	return rows
}

func (m *audioWorkbench) plainEditorRows(name string, editor textarea.Model, active bool) []string {
	heading := "  " + m.muted().Render(name)
	if active {
		heading = m.selected("› "+name, 2+len(name))
	}
	rows := []string{heading}
	for _, line := range strings.Split(m.editorView(editor), "\n") {
		rows = append(rows, "  "+line)
	}
	return rows
}

// Keep keyboard controls distinct from their quieter descriptions without
// changing footer text, spacing, or focus styles.
func (m *audioWorkbench) keyHint(key, action string) string {
	text := m.accent().Bold(false).Render(key)
	if action != "" {
		text += " " + m.muted().Render(action)
	}
	return text
}

func (m *audioWorkbench) hintLine(pairs ...[2]string) string {
	items := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		items = append(items, m.keyHint(pair[0], pair[1]))
	}
	return strings.Join(items, "  ")
}

func (m *audioWorkbench) shortcutLine(pairs ...[2]string) string {
	line := ""
	for _, pair := range pairs {
		item := m.keyHint(pair[0], pair[1])
		if line != "" {
			item = "  " + item
		}
		if ansi.StringWidth(line+item) > m.audioWidth()-2 {
			break
		}
		line += item
	}
	return "  " + line
}

// Keep all editing controls available when a footer needs two rows.
func (m *audioWorkbench) formShortcutRows(pairs ...[2]string) []string {
	var rows []string
	line := ""
	for _, pair := range pairs {
		item := m.keyHint(pair[0], pair[1])
		if line != "" && ansi.StringWidth(line)+2+ansi.StringWidth(item) > m.audioWidth()-2 {
			rows = append(rows, "  "+line)
			line = ""
		}
		if line != "" {
			line += "  "
		}
		line += item
	}
	return append(rows, "  "+line)
}

func (m *audioWorkbench) View() tea.View {
	if m.quit {
		return tea.NewView("")
	}
	if !m.usable() {
		rows := []string{"Resize to 40 x 12."}
		if m.generationCancel != nil && !m.stoppingGeneration {
			rows = append(rows, m.keyHint("Esc", "stops generation."))
		}
		return m.panelView(append(rows, m.keyHint("Ctrl+C", "exits.")), nil, nil, nil)
	}
	switch m.modal {
	case "recovery":
		return m.failureView()
	case "info":
		return m.helpView()
	case "more":
		if m.inlineActions() {
			return m.workspaceView()
		}
		return m.moreView()
	case "history":
		return m.historyView(time.Now())
	case "clear-history":
		return m.clearHistoryView()
	case "choice":
		return m.choiceView()
	case "save":
		return m.saveView()
	case "seek":
		if m.framed() {
			return m.workspaceView()
		}
		return m.seekView()
	case "speed":
		lines := []string{m.strong().Render("  Speed"), "  " + m.editorView(m.speedInput), "  " + m.muted().Render(fmt.Sprintf("0.25–%.2f×", maxAudioSpeed(m.settings.Model)))}
		lines = append(lines, m.feedbackLines()...)
		footer := m.formShortcutRows([2]string{"Enter", "apply"}, [2]string{"Esc", "back"})
		return m.panelView(lines, nil, footer, audioEditorCursor(m.speedInput, 2, 1))
	}
	if m.focus == audioFocusCommand && !m.busy {
		return m.commandView()
	}
	if m.framed() {
		return m.workspaceView()
	}

	if m.focus == 4 {
		lines := m.workspaceAudioHeader()
		details, footer := m.workspaceDetails(), m.workspaceFooter()
		controls := m.workspacePlayerControls()
		budget := m.audioHeight() - len(lines) - len(controls) - len(details) - len(footer)
		// Keep the seek rail visible when a save receipt and recovery hint share this screen.
		if !m.result.hasWaveform() || budget > 2 {
			lines = append([]string{m.strong().Render("Text to speech")}, lines...)
			budget--
		}
		wave := m.workspaceWaveformRows(budget)
		free := budget - len(wave)
		if len(wave) > 0 && free > 0 && (m.result == nil || len(m.result.savedPaths) == 0) {
			// Keep the inline frame the same height when the save receipt appears.
			controls = append(controls, "")
			free--
		}
		if len(wave) > 0 && free > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, wave...)
		lines = append(lines, controls...)
		return m.panelView(lines, details, footer, nil)
	}
	rows, cursor, active := m.formRows(true)
	actions := m.formActionRows()
	if m.focus == 2 && m.setting >= 4 && m.setting <= audioSettingMore {
		active = len(rows)
		if len(actions) > 1 {
			active += m.setting - 4
		}
	}
	rows = append(rows, actions...)
	details := m.workspaceDetails()
	footer := m.workspaceFooter()
	if warning := m.retainedGenerationErrorRow(m.audioWidth()); warning != "" {
		details = []string{warning}
	} else if m.result == nil {
		rows = append(rows, "  "+m.emptyAudioStatus())
	}
	// Keep the active field visible even in the smallest usable terminal.
	room := max(1, m.audioHeight()-len(details)-len(footer))
	if cursor != nil {
		active = cursor.Y
	}
	start := max(0, active-room+2)
	start = min(start, max(0, len(rows)-room))
	if cursor != nil {
		cursor.Y -= start
	}
	rows = rows[start:min(len(rows), start+room)]
	return m.panelView(rows, details, footer, cursor)
}

// Position the native caret from the rendered rows so disclosures and validation
// messages can move it without duplicating the layout in a second calculation.
func (m *audioWorkbench) formRows(compact bool) ([]string, *tea.Cursor, int) {
	script, cursor := m.scriptRows(compact)
	settings, settingsCursor, active := m.settingsRows()
	if m.splitComposer() {
		// Cursor coordinates start within each column. Only the active editor owns a caret.
		offset := m.composerWidth() + audioColumnGap
		delivery := m.focus == 2 && (m.setting < 4 || m.setting == audioSettingDisclosure)
		right := append([]string{m.composerHeading("Delivery", delivery)}, settings...)
		if settingsCursor != nil {
			settingsCursor.X += offset
			settingsCursor.Y++
			cursor = settingsCursor
		}
		rows := make([]string, max(len(script), len(right)))
		for i := range rows {
			if i < len(script) {
				rows[i] = ansi.Truncate(script[i], m.composerWidth(), "…")
			}
			if i < len(right) {
				rows[i] += strings.Repeat(" ", offset-ansi.StringWidth(rows[i])) + right[i]
			}
		}
		return rows, cursor, active + 1
	}
	if !compact && m.height >= 32 {
		script = append(script, "")
	}
	if settingsCursor != nil {
		settingsCursor.Y += len(script)
		cursor = settingsCursor
	}
	if active < 0 {
		active = 0
	} else {
		active += len(script)
	}
	return append(script, settings...), cursor, active
}

func (m *audioWorkbench) composerHeading(title string, focused bool) string {
	style := m.strong()
	if focused && !m.busy && m.modal == "" && m.framed() {
		style = m.accent()
	}
	return "  " + style.Render(title)
}

func (m *audioWorkbench) scriptRows(compact bool) ([]string, *tea.Cursor) {
	labelWidth := m.formLabelWidth()
	title := "Text to speech"
	if m.studioLayout() {
		title = "Script"
	}
	heading := m.composerHeading(title, false)
	focused := m.focus == 0 && (!m.busy || m.stoppingGeneration)
	if focused && m.modal == "" {
		heading = m.selected("› "+title, 2+ansi.StringWidth(title))
	}
	if count := m.input.LineCount(); !compact && count > 1 {
		location := fmt.Sprintf("%d lines", count)
		if focused {
			location = fmt.Sprintf("Line %d of %d", m.input.Line()+1, count)
		}
		gap := m.composerWidth() - 2 - ansi.StringWidth(heading) - len(location)
		if gap >= 2 {
			heading += strings.Repeat(" ", gap) + m.muted().Render(location)
		}
	}
	rows := []string{heading}
	var cursor *tea.Cursor
	const indent = "  "
	if focused {
		cursor = audioEditorCursor(m.input, len(indent), len(rows))
	}
	for _, line := range strings.Split(m.editorView(m.input), "\n") {
		rows = append(rows, indent+line)
	}
	validation := m.fieldValidationRows(audioFieldText)
	spareEditorRow := m.input.LineCount() == 1 && m.input.LineInfo().Height < m.input.Height()
	// Keep the same writing space when a recording arrives.
	if !m.studioLayout() && m.splitComposer() && m.height >= 30 && len(validation) == 0 {
		for len(rows)-1 < min(6, m.audioHeight()/7) {
			rows = append(rows, indent)
			spareEditorRow = true
		}
	}
	rows = append(rows, validation...)
	// A short draft already has a spare editor row before Instructions.
	if !compact && (m.studioLayout() || !spareEditorRow || len(validation) > 0) {
		rows = append(rows, "")
	}
	instructions := m.instructions
	switch {
	case !m.instructionsSupported():
		label := m.muted().Render(fmt.Sprintf("%-*s", labelWidth, "Instructions"))
		rows = append(rows, "  "+label+" "+m.muted().Render("Not used by this model"))
		if !compact && instructions.Value() != "" {
			value := readable.Text(strings.Join(strings.Fields(instructions.Value()), " "))
			rows = append(rows, strings.Repeat(" ", labelWidth+3)+m.muted().Render(value))
		}
	case m.focus == 1 && !m.busy:
		if compact {
			cursor = audioEditorCursor(instructions, 2, len(rows)+1)
			rows = append(rows, m.plainEditorRows("Instructions", instructions, true)...)
		} else {
			cursor = audioEditorCursor(instructions, labelWidth+3, len(rows))
			rows = append(rows, m.inlineEditorRows("Instructions", instructions, true, labelWidth)...)
		}
	case !compact && instructions.Height() > 1:
		// Generating moves focus to Audio. Keep multiline instructions in their existing rows.
		rows = append(rows, m.inlineEditorRows("Instructions", instructions, false, labelWidth)...)
	default:
		value := readable.Text(strings.Join(strings.Fields(instructions.Value()), " "))
		if value == "" {
			value = m.muted().Render("Optional")
		}
		label := m.muted().Render(fmt.Sprintf("%-*s", labelWidth, "Instructions"))
		rows = append(rows, "  "+label+" "+value)
	}

	return rows, cursor
}

func (m *audioWorkbench) settingsRows() ([]string, *tea.Cursor, int) {
	labelWidth := m.settingsLabelWidth()
	var rows []string
	var cursor *tea.Cursor
	focusRow := -1
	fields := []int{1, audioSettingDisclosure}
	if m.settingsExpanded {
		fields = append(fields, 0, 2, 3)
	}
	for _, field := range fields {
		active := !m.busy && m.focus == 2 && m.setting == field
		if active {
			focusRow = len(rows)
		}
		var name, value string
		switch field {
		case 0:
			name, value = "Model", m.primaryText().Render(audioChoiceLabel(0, m.settings.Model))
		case 1:
			voice := audioHistoryCell(readable.ChoiceTitle(m.settings.Voice))
			name, value = "Voice", m.primaryText().Render(voice)
			if !audioSupportsVoice(m.settings.Model, m.settings.Voice) {
				value = m.warningStyle().Render(voice + "  Unavailable")
			}
		case 2:
			name, value = "Format", m.primaryText().Render(audioChoiceLabel(2, m.settings.Format))
		case 3:
			name, value = "Speed", m.primaryText().Render(fmt.Sprintf("%.2f x", m.settings.Speed))
		case audioSettingDisclosure:
			name = "Settings"
			value = m.settingsSummary(active)
		}
		if active && field == 3 && m.speedEditing {
			cursor = audioEditorCursor(m.speedInput, labelWidth+3, len(rows))
			rows = append(rows, m.inlineEditorRows(name, m.speedInput, true, labelWidth)...)
		} else if active && field == audioSettingDisclosure && m.framed() {
			// The selection identifies the control. Its summary keeps the value hierarchy.
			rows = append(rows, m.selected("› "+name, labelWidth+2)+" "+value)
		} else {
			label := m.muted().Render(fmt.Sprintf("%-*s", labelWidth, name))
			rows = append(rows, m.choiceRow(label+" "+value, active, m.settingsWidth()))
		}
		rows = append(rows, m.fieldValidationRows(field)...)
	}
	return rows, cursor, focusRow
}

func (m *audioWorkbench) fieldValidationRows(field int) []string {
	message := m.fieldValidation(field)
	if message == "" {
		return nil
	}
	width := m.settingsWidth()
	if field == audioFieldText {
		width = m.composerWidth()
	}
	lines := strings.Split(ansi.Wrap(message, max(1, width-2), ""), "\n")
	for i, line := range lines {
		lines[i] = "  " + m.warningStyle().Render(line)
	}
	return lines
}

// Keep related actions in one row, matching Left/Right navigation.
func (m *audioWorkbench) formActionRows() []string {
	active := !m.busy && m.focus == 2 && m.setting == 4
	generate := m.actionRow(m.primaryText().Render("Generate speech"), active)
	if m.busy && !m.framed() {
		generate = m.label(m.progressView(), active)
	}
	if m.inlineActions() {
		if !active || m.busy {
			generate += " "
		}
		cells := []string{generate}
		for index, name := range m.moreItems() {
			selected := m.modal == "more" && index == m.moreChoice && !m.busy
			cell := m.actionRow(m.actionName(name), selected)
			if !selected {
				cell += " "
			}
			cells = append(cells, cell)
		}
		// Reserve Last error so a playback failure cannot shift the other actions.
		for _, gap := range []string{"   ", "  ", " "} {
			row := strings.Join(cells, gap)
			width := ansi.StringWidth(row)
			if !m.activeFailure() && gap != " " {
				width += len(gap) + len("Last error") + 3
			}
			if width <= m.audioWidth() {
				return []string{row}
			}
		}
		return []string{cells[0], strings.Join(cells[1:], " ")}
	}
	rows := []string{
		generate,
		m.actionRow(m.muted().Render("History"), m.focus == 2 && m.setting == audioSettingHistory),
		m.actionRow(m.muted().Render("More actions…"), m.focus == 2 && m.setting == audioSettingMore),
	}
	if m.framed() {
		// Selected actions include a trailing cell. Reserve it before focus moves.
		for i, setting := range []int{4, audioSettingHistory, audioSettingMore} {
			if m.busy || m.focus != 2 || m.setting != setting {
				rows[i] += " "
			}
		}
	}
	joined := strings.Join(rows, "  ")
	if ansi.StringWidth(joined) <= m.audioWidth() {
		return []string{joined}
	}
	return rows
}

func (m *audioWorkbench) actionRow(label string, active bool) string {
	active = active && !m.busy
	if active && m.framed() {
		return m.selected("› "+label+" ", ansi.StringWidth(label)+3)
	}
	if active {
		label = m.primaryText().Render(label)
	} else if m.busy {
		label = m.muted().Render(label)
	}
	return m.label(label, active)
}

func (m *audioWorkbench) playbackActionRow(label string, active bool) string {
	return m.playerActionRow(label, active, 15)
}

func (m *audioWorkbench) playerActionRow(label string, active bool, width int) string {
	active = active && !m.busy
	if active {
		return m.selected("› "+label, max(width, ansi.StringWidth(label)+2))
	}
	return m.actionRow(label, false)
}

func (m *audioWorkbench) emptyAudioStatus() string {
	if m.playerNotice != "" {
		return m.warningStyle().Render(m.playerNotice)
	}
	return m.muted().Render("Your recording will appear here.")
}

const audioPlayerStatusWidth = 2 + len("Generating") // One dot and a space before the longest label.

// The status follows generation and the retained player's playback state.
func (m *audioWorkbench) playerStatus() string {
	r := m.result
	switch {
	case m.stoppingGeneration:
		return m.muted().Render("● Stopping")
	case m.busy && m.note == "Working: generate":
		return m.accent().Bold(false).Render("● Generating")
	case r == nil:
		return m.muted().Render("○ Idle")
	case m.playing:
		return m.accent().Bold(false).Render("● Playing")
	case r.finished, r.seekDuration() > 0 && r.playbackPosition() >= r.seekDuration():
		return m.playbackProgressStyle().Render("● Completed")
	case r.resumable:
		return m.warningStyle().Render("● Paused")
	case r.playbackPosition() > 0:
		return m.warningStyle().Render("● Stopped")
	default:
		return m.muted().Render("○ Ready")
	}
}

// Preserve the filename end without splitting a display grapheme or escape.
func audioPathSuffix(path string, available int) string {
	if available <= 0 {
		return ""
	}
	path = strings.NewReplacer("\n", `\n`, "\t", `\t`).Replace(readable.Text(path))
	width := 0
	for remaining := path; len(remaining) > 0; {
		_, cells, consumed := cliterminal.Sequence(remaining)
		width += cells
		remaining = remaining[consumed:]
	}
	if width <= available {
		return path
	}
	for len(path) > 0 && width > available-1 {
		_, cells, consumed := cliterminal.Sequence(path)
		path = path[consumed:]
		width -= cells
	}
	return "…" + path
}

func (m *audioWorkbench) resultHintRows() []string {
	var lines []string
	if m.focus == 4 {
		r := m.result
		above := [2]string{"↑", "form"}
		if m.inlineActions() {
			above[1] = "Generate"
			if m.setting == audioSettingMore || m.setting == audioSettingHistory {
				above[1] = "Actions"
			}
		}
		if r == nil && !m.busy {
			keys := m.withFailureShortcut(above, [2]string{"Ctrl+G", "Generate"}, [2]string{"Esc", "back"})
			return m.formShortcutRows(keys...)
		}
		playAction := "play"
		if r != nil {
			playAction = strings.ToLower(m.playbackVerb())
		}
		navigation := [][2]string{{"←→", "choose"}, above}
		if r.hasWaveform() {
			navigation[1] = [2]string{"↑", "waveform"}
		}
		control := [2]string{"Space", playAction}
		if !m.waveformFocused {
			switch m.resultAction {
			case audioSaveAction:
				control = [2]string{"Enter", "save"}
			case audioTimeAction:
				control = [2]string{"Enter", "set time"}
			}
		}
		if m.waveformFocused {
			navigation = [][2]string{{"←→", "seek"}, above, {"↓", "controls"}}
		}
		if r.seekDuration() > 0 && (m.waveformFocused || m.resultAction != audioTimeAction) {
			navigation = append(navigation, [2]string{"G", "time"})
		}
		movement := m.hintLine(navigation...)
		controlKeys := m.withFailureShortcut(control, [2]string{"Esc", "back"})
		controls := m.hintLine(controlKeys...)
		movementWidth, controlsWidth := ansi.StringWidth(movement), ansi.StringWidth(controls)
		if movementWidth+controlsWidth+4 <= m.audioWidth()-2 {
			lines = append(lines, "  "+movement+"    "+controls)
		} else if longest := max(movementWidth, controlsWidth); longest <= m.audioWidth() {
			// Keep navigation and playback on separate lines when the footer wraps.
			indent := strings.Repeat(" ", min(2, m.audioWidth()-longest))
			lines = []string{indent + movement, indent + controls}
		} else {
			lines = m.formShortcutRows(append(navigation, controlKeys...)...)
		}
	}
	return lines
}

func (m *audioWorkbench) saveView() tea.View {
	compact := m.height < 24 || m.width < 60
	lines := []string{m.strong().Render("  Save audio")}
	if m.result != nil {
		lines = append(lines, "  "+m.muted().Render(strings.ToUpper(m.result.entry.Settings.Format)+"  "+audioFileSize(m.result.entry.Bytes)+"  Full recording"))
	}
	if !compact {
		lines = append(lines, "")
	}
	var cursor *tea.Cursor
	for i, editor := range []textarea.Model{m.path, m.saveFolder} {
		name := []string{"Filename", "Save to"}[i]
		labelWidth := 14
		if compact {
			labelWidth = 8
		}
		if m.saveFocus == i {
			start := len(lines)
			lines = append(lines, m.inlineEditorRows(name, editor, true, labelWidth)...)
			cursor = audioEditorCursor(editor, labelWidth+3, start)
		} else {
			value := readable.Text(editor.Value())
			lines = append(lines, m.label(m.muted().Render(fmt.Sprintf("%-*s", labelWidth, name))+" "+value, false))
		}
	}
	if !compact {
		lines = append(lines, "")
	}
	lines = append(lines, m.actionRow("Save audio", m.saveFocus == 2))
	hint := m.hintLine([2]string{"Enter", "save"}, [2]string{"Tab", "edit"}, [2]string{"Esc", "back"})
	if m.saveFocus == 1 {
		hint = m.hintLine([2]string{"Tab", "next"}, [2]string{"Enter", "done"}, [2]string{"Esc", "back"})
	}
	lines = append(lines, m.feedbackLines()...)
	return m.panelView(lines, nil, []string{"  " + hint}, cursor)
}

func audioFileSize(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	value := float64(bytes)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		value /= 1024
		if value < 1024 || unit == "EiB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return ""
}

var audioActionDescriptions = map[string]string{
	"History": "Find a recording", "Preview voice": "Hear a sample",
	"Clear form": "Reset the draft", "View command": "Inspect or copy",
	"Help": "Keyboard shortcuts", "Last error": "Recovery details",
}

func (m *audioWorkbench) actionName(label string) string {
	switch label {
	case "Clear form":
		return m.warningStyle().Render(label)
	case "Last error":
		return m.failureStyle().Render(label)
	default:
		return label
	}
}

func (m *audioWorkbench) actionRows(width, active int) []string {
	items := m.moreItems()
	var rows []string
	for index, label := range items {
		// Reserve space for the heading, footer, and gaps before separating utility actions.
		if label == "View command" && len(items)+5 <= m.audioHeight() {
			rows = append(rows, "")
		}
		description := ansi.Truncate(audioActionDescriptions[label], width-18, "…")
		row := m.actionName(label) + strings.Repeat(" ", 16-ansi.StringWidth(label)) + m.muted().Render(description)
		rows = append(rows, m.choiceRow(row, index == active, width))
	}
	return rows
}

func (m *audioWorkbench) moreView() tea.View {
	lines := []string{"  " + m.strong().Render("More actions"), ""}
	lines = append(lines, m.actionRows(m.audioWidth(), m.moreChoice)...)
	footer := m.formShortcutRows([2]string{"↑↓", "choose"}, [2]string{"Enter", "open"}, [2]string{"Esc", "back"})
	return m.panelView(lines, nil, footer, nil)
}

func (m *audioWorkbench) feedbackLines() []string {
	if m.activeFailure() && m.note == m.failureNote {
		return m.failureSummaryRows()
	}
	note := m.note
	if note == "" {
		return nil
	}
	lines := strings.Split(ansi.Wrap(readable.Text(note), max(1, m.audioWidth()), ""), "\n")
	if len(lines) > 2 {
		lines = []string{lines[0], ansi.Truncate(strings.Join(lines[1:], " "), m.audioWidth(), "…")}
	}
	return lines
}

// Keep status and selection details inside the panel. Only keyboard shortcuts
// follow its bottom border. Each group can contain wrapped terminal rows.
func (m *audioWorkbench) panelView(body, details, shortcuts []string, cursor *tea.Cursor) tea.View {
	width, height := m.audioWidth(), m.audioHeight()
	if !m.usable() {
		width = max(1, m.width-1)
	}
	fit := func(lines []string) []string {
		var rows []string
		for _, line := range lines {
			for _, row := range strings.Split(line, "\n") {
				rows = append(rows, ansi.Truncate(row, width, "…"))
			}
		}
		return rows
	}
	body, details, shortcuts = fit(body), fit(details), fit(shortcuts)
	shortcuts = shortcuts[:min(len(shortcuts), height)]
	details = details[:min(len(details), height-len(shortcuts))]
	bodyLimit := height - len(details) - len(shortcuts)
	body = body[:min(len(body), bodyLimit)]
	visibleBody := len(body)

	var rows []string
	inset := "  "
	if m.framed() {
		border := m.borderStyle()
		rule := strings.Repeat("─", width)
		edge := border.Render("│")
		rows = append(rows, border.Render("╭"+rule+"╮"))
		body = append(body, make([]string, bodyLimit-len(body))...)
		for _, row := range append(body, details...) {
			rows = append(rows, edge+row+strings.Repeat(" ", width-ansi.StringWidth(row))+edge)
		}
		rows = append(rows, border.Render("╰"+rule+"╯"))
		inset = " " // Align shortcuts with body text across the border cell.
	} else {
		if !m.usable() {
			inset = ""
		}
		for _, row := range append(body, details...) {
			rows = append(rows, inset+row)
		}
	}
	for _, row := range shortcuts {
		rows = append(rows, inset+row)
	}
	view := tea.NewView(strings.Join(rows, "\n"))
	view.Cursor = m.panelCursor(cursor, visibleBody)
	return view
}
