package audio

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/readable"
)

func (m *terminalTranslationModel) sizeTranslationEditor(edit *textarea.Model) {
	width, height := m.translationViewport(m.expanded)
	if m.fields()[m.form.row] == "File" {
		edit.SetWidth(max(1, width-3))
		edit.SetHeight(1)
		return
	}
	edit.SetWidth(max(1, width-1)) // Keep a cell for the caret at the end of a line.
	// Refresh wrapped content before SetHeight scrolls the viewport to the caret.
	_ = edit.View()
	rows := 6
	if m.expanded {
		rows = 12
	}
	edit.SetHeight(max(1, min(rows, height-8)))
}

func (m *terminalTranslationModel) setupView(l translationLayout) tea.View {
	if m.form.languagesOpen {
		return m.translationLanguagePicker(l)
	}
	if m.form.settingsOpen && m.form.editor == nil {
		return m.translationSettingsView(l)
	}
	field := m.fields()[m.form.row]
	title := "Live translation"
	var controls [][2]string
	var rows []string
	var focus int
	var cursor *tea.Cursor
	inlineFile := field == "File" && m.form.editor != nil
	switch {
	case inlineFile:
		rows, focus, cursor = m.setupRows(l)
		controls = [][2]string{{"Tab", "complete"}, {"Enter", "apply"}, {"Esc", "cancel"}}
		if len(m.form.completion.matches) > 0 {
			rows = slices.Insert(rows, focus+1, m.fileMatchRows(l)...)
			if len(m.form.completion.matches) > 1 {
				controls[0] = [2]string{"↑↓", "choose"}
			}
			controls[1][1] = "select file"
		} else if hint := m.form.completion.hint; hint != "" {
			rows = slices.Insert(rows, focus+1, "  "+l.muted.Render(hint))
		}
		if filePathEndsInSeparator(m.form.editor.Value()) {
			controls[1][1] = "open folder"
		}
		if len(m.form.completion.matches) <= 1 {
			controls = append(controls, [2]string{"↑↓", "move"})
		}
	case m.form.editor != nil:
		title = "Edit " + strings.ToLower(field)
		if field == "Audio model" {
			title = "Edit translation model"
		} else if field == "Transcription" {
			title = "Edit transcription model"
		}
		edit := m.form.editor
		rows = strings.Split(edit.View(), "\n")
		// Bubbles pads its viewport to the scroll height. Draw only the rows the draft occupies.
		rows = rows[:min(len(rows), audioEditorHeight(*edit, edit.Height()))]
		cursor = audioEditorCursor(*edit, 0, 0)
		if cursor != nil {
			focus = cursor.Y
		}
		controls = [][2]string{{"Enter", "apply"}}
		if field == "Text" {
			controls = append(controls, [2]string{"Alt+Enter", "new line"})
		}
		controls = append(controls, [2]string{"Esc", "cancel"})
	default:
		rows, focus, cursor = m.setupRows(l)
		controls = m.setupKeys(field)
	}
	shortcuts := m.shortcuts(l, 2, controls...)
	header := []string{l.title.Render(title), l.divider}
	if m.form.editor == nil || inlineFile {
		header = m.translationSetupHeader(l, field == "Language")
	}
	var notice []string
	if m.note != "" && !inlineFile {
		style := audioFailureStyle(m.color, m.dark)
		message := m.note
		var help translationSetupHelp
		shortHelp := m.retrySetup && errors.As(m.lastErr, &help) && message == m.lastErr.Error()
		if shortHelp {
			message = help.summary
		}
		wrapped := strings.Split(ansi.Wrap(readable.Text(message), l.width, ""), "\n")
		limit := 3
		if m.form.editor != nil {
			limit = 2
		}
		if len(wrapped) > limit {
			wrapped[limit-1] = ansi.Truncate(strings.Join(wrapped[limit-1:], " "), l.width, "…")
			wrapped = wrapped[:limit]
		}
		notice = append(notice, "")
		for _, line := range wrapped {
			notice = append(notice, style.Render(line))
		}
		if shortHelp && m.form.editor == nil {
			for _, line := range strings.Split(ansi.Wrap(readable.Text(help.action), l.width, ""), "\n") {
				notice = append(notice, l.muted.Render(line))
			}
		}
	}
	if m.speakerCheck != nil && field == "Start" {
		notice = append(notice, strings.Split(ansi.Wrap(l.muted.Render(m.speakerCheck.note), l.width, ""), "\n")...)
	}
	available := max(1, l.height-len(header)-len(shortcuts)-len(notice))
	start := max(0, focus-available+1)
	if cursor != nil {
		cursor.Y = len(header) + focus - start
	}
	rows = append(header, rows[start:min(len(rows), start+available)]...)
	rows = append(rows, notice...)
	return l.panel(rows, shortcuts, cursor)
}

func (m *terminalTranslationModel) translationLanguagePicker(l translationLayout) tea.View {
	columnWidth := l.width / 2
	rows := []string{l.title.Render("Translate to"), l.divider}
	choice := func(index int) string {
		code := translationLanguages[index]
		name := audiolive.LanguageName(code)
		row := "  " + name
		if index == m.form.languageIndex {
			row = l.accent.Render("› " + name)
		}
		if code == m.options.Config.Language {
			row += l.muted.Render(" ✓")
		}
		return row
	}
	columnRows := translationLanguageColumnRows()
	for i := range columnRows {
		line := choice(i)
		if right := i + columnRows; right < len(translationLanguages) {
			line += strings.Repeat(" ", columnWidth-ansi.StringWidth(line)) + choice(right)
		}
		rows = append(rows, line)
	}
	shortcuts := m.shortcuts(l, 2, [2]string{"Arrows", "choose"}, [2]string{"Enter", "set"}, [2]string{"Esc", "back"})
	return l.panel(rows, shortcuts, nil)
}

func (m *terminalTranslationModel) translationSettingsView(l translationLayout) tea.View {
	fields := m.fields()
	header := []string{l.title.Render("Settings"), l.divider}
	var rows []string
	var focusEnd int
	action := "edit"
	for i, field := range fields {
		label := field
		indent := ""
		switch field {
		case "Audio model":
			indent, label = "  ", "Translation"
		case "Transcription":
			indent = "  "
		case "Text model":
			indent, label = "  ", "Typed text"
		}
		name := indent + "  " + l.muted.Render(label)
		if i == m.form.row {
			name = indent + l.accent.Render("› "+label)
			if field == "Playback" || field == "Noise reduction" {
				action = "toggle"
			}
		}
		if field == "Models" {
			disclosure, command := "▸", "expand"
			if m.form.modelsExpanded {
				disclosure, command = "▾", "collapse"
			}
			rows = append(rows, name+"  "+l.muted.Render(disclosure))
			if i == m.form.row {
				focusEnd, action = len(rows), command
			}
			continue
		}
		value := m.fieldValue(field)
		const valueColumn = 18
		if field == "Playback" && m.options.Listen {
			value += " · " + m.outputLabel()
		}
		if field == "Save folder" || field == "Playback" {
			value = ansi.Truncate(value, l.width-valueColumn, "…")
		}
		if valueColumn+ansi.StringWidth(value) <= l.width {
			rows = append(rows, name+strings.Repeat(" ", valueColumn-ansi.StringWidth(name))+value)
		} else {
			rows = append(rows, name, "    "+ansi.Truncate(value, l.width-4, "…"))
		}
		if i == m.form.row {
			focusEnd = len(rows)
		}
	}
	controls := [][2]string{{"Enter", action}}
	if fields[m.form.row] == "Playback" {
		controls = append(controls, [2]string{"P", "test sound"})
		if m.speakerCheck != nil {
			rows = slices.Insert(rows, focusEnd, strings.Split(ansi.Wrap(l.muted.Render(m.speakerCheck.note), l.width, ""), "\n")...)
		}
	}
	controls = append(controls, [2]string{"↑↓", "move"}, [2]string{"Esc", "back"})
	footer := m.shortcuts(l, 2, controls...)
	room := max(1, l.height-len(header)-len(footer))
	start := max(0, focusEnd-room)
	return l.panel(append(header, rows[start:min(len(rows), start+room)]...), footer, nil)
}

func (m *terminalTranslationModel) translationSetupHeader(l translationLayout, focused bool) []string {
	title := l.title.Render("Live translation")
	language := m.fieldValue("Language")
	control := "  " + l.muted.Render("To") + " " + language
	if focused {
		control = l.accent.Render("› To " + language)
	}
	// Reserve the widest language name to keep the label stationary.
	const languageWidth = 10
	control += strings.Repeat(" ", max(0, languageWidth-ansi.StringWidth(language)))
	if l.width >= ansi.StringWidth(title)+2+ansi.StringWidth(control) {
		return []string{l.heading(title, control), l.divider}
	}
	return []string{title, control, l.divider}
}

func (m *terminalTranslationModel) translationInputTabs(l translationLayout, focused bool) []string {
	selected := l.accent.Bold(m.color)
	if m.color && m.dark {
		blue := "#6C90F2"
		switch m.colorProfile {
		case colorprofile.ANSI256:
			blue = "69"
		case colorprofile.ANSI:
			blue = "12"
		}
		selected = selected.Foreground(lipgloss.Color(blue))
	}
	var tabs []string
	for i, name := range translationSources {
		if translationSource(i) == m.form.source {
			tabs = append(tabs, selected.Render("["+name+"]"))
		} else {
			tabs = append(tabs, l.muted.Render(" "+name+" "))
		}
	}
	// Reserve the bracket cells on every tab so switching inputs keeps each label in place.
	input := strings.Join(tabs, "")
	label := "  " + l.muted.Render("Input")
	if focused {
		label = l.accent.Bold(m.color).Render("› Input")
	}
	if ansi.StringWidth(label)+2+ansi.StringWidth(input) <= l.width {
		return []string{label + "  " + input}
	}
	// At the minimum width, the three fixed-width tabs use the entire row.
	return []string{label, input}
}

func (m *terminalTranslationModel) setupRows(l translationLayout) ([]string, int, *tea.Cursor) {
	fields := m.fields()
	current := fields[m.form.row]
	rows := m.translationInputTabs(l, current == "Source")
	focus := 0
	var cursor *tea.Cursor
	for _, field := range fields[2:] {
		active := field == current
		if active {
			focus = len(rows)
		}
		var line string
		switch field {
		case "File":
			line, cursor = m.fileSetupRow(l, active)
			rows = append(rows, line)
			continue
		case "Text":
			rows = append(rows, m.translationDraftRow(l, field, active))
			continue
		case "History":
			line = l.muted.Render("Translation history")
		case "Start":
			line = l.title.Render(m.setupAction())
		}
		choice := m.translationChoice(l.width, line, active)
		if field == "Start" && m.form.source != translationText {
			destination := "Sound off"
			if m.options.Listen {
				destination = "Output: " + m.outputLabel()
			}
			available := l.width - ansi.StringWidth(choice) - 2
			if ansi.StringWidth(destination) <= available {
				choice = l.heading(choice, l.muted.Render(destination))
			} else {
				rows = append(rows, choice)
				choice = "  " + l.muted.Render(ansi.Truncate(destination, l.width-2, "…"))
			}
		}
		rows = append(rows, choice)
	}
	return rows, focus, cursor
}

func (m *terminalTranslationModel) fileSetupRow(l translationLayout, active bool) (string, *tea.Cursor) {
	path, expand := m.form.path, m.form.pathEntered
	editing := active && m.form.editor != nil
	if editing {
		path, expand = m.form.editor.Value(), true
		if len(m.form.completion.matches) > 0 && filePathEndsInSeparator(path) {
			// A highlighted folder still belongs to the directory being browsed.
			path = path[:len(path)-1]
		}
	}
	const label = "  Folder  "
	folder := translationFileFolder(path, m.form.workingDir, expand)
	// Keep space for the file even when the current folder is deeply nested.
	folderWidth := min((l.width-len(label))/2, l.width-len(label)-4-len(shortTranslationFileExample))
	if ansi.StringWidth(folder) > folderWidth {
		leaf := "…" + string(filepath.Separator) + filepath.Base(folder)
		if ansi.StringWidth(leaf) <= folderWidth {
			folder = leaf
		}
	}
	prefix := l.muted.Render(label) + translationPathTail(folder, folderWidth) + "  "
	offset := ansi.StringWidth(prefix)
	l.width -= offset
	if editing {
		entry, cursor := m.fileEntryView(l)
		cursor.X += offset
		return prefix + entry, cursor
	}
	return prefix + m.translationDraftRow(l, "File", active), nil
}

func (m *terminalTranslationModel) fileMatchRows(l translationLayout) []string {
	c := &m.form.completion
	count := min(3, len(c.matches))
	start := max(0, min(c.index-1, len(c.matches)-count))
	var rows []string
	for i, path := range c.matches[start : start+count] {
		name := filepath.Base(path)
		if filePathEndsInSeparator(path) {
			name += string(filepath.Separator)
		}
		name = translationPathTail(readable.InlineText(name), l.width-4)
		if start+i == c.index {
			rows = append(rows, "  "+l.accent.Render("› "+name))
		} else {
			rows = append(rows, "    "+l.muted.Render(name))
		}
	}
	return rows
}

// A path occupies one row. Keep the caret and the surrounding filename visible
// even when wide characters or a long paste extend past the panel edge.
func (m *terminalTranslationModel) fileEntryView(l translationLayout) (string, *tea.Cursor) {
	edit := m.form.editor
	path := []rune(edit.Value())
	width := l.width - 2
	after := string(path[edit.Column():])
	room := width - max(1, min(ansi.StringWidth(after), width/3))
	before := translationPathTail(string(path[:edit.Column()]), room)
	cursor := tea.NewCursor(2+ansi.StringWidth(before), 0)
	cursor.Shape, cursor.Blink = tea.CursorBar, true
	value := before + after
	if len(path) == 0 {
		value = l.muted.Render(translationFilePrompt(width))
	}
	return l.accent.Render("› ") + ansi.Truncate(value, width, ""), cursor
}

func translationPathTail(path string, width int) string {
	if width <= 0 {
		return ""
	}
	cells := ansi.StringWidth(path)
	if cells <= width {
		return path
	}
	for cells > width-1 {
		glyph, size := ansi.FirstGraphemeCluster(path, ansi.GraphemeWidth)
		path, cells = path[len(glyph):], cells-size
	}
	return "…" + path
}

func (m *terminalTranslationModel) translationDraftRow(l translationLayout, field string, active bool) string {
	label, prompt := "Draft", "Write or paste text…"
	if field == "File" {
		label, prompt = "File", translationFilePrompt(l.width-2)
	}
	if m.emptySetupInput() != "" {
		marker := "  "
		if active {
			marker = l.accent.Render("› ")
		}
		return marker + l.muted.Render(prompt)
	}
	value := m.fieldValue(field)
	if field == "File" {
		if ansi.StringWidth(value)+len(label)+4 > l.width {
			// The folder is already visible beside the file. Give the filename
			// the remaining cells instead of repeating the directory or label.
			name := translationPathTail(filepath.Base(value), l.width-2)
			if active {
				return l.accent.Render("› " + name)
			}
			return "  " + name
		}
	}
	line := l.muted.Render(label) + "  " + value
	if active {
		return l.accent.Render("› " + ansi.Strip(line))
	}
	return "  " + line
}

func (m *terminalTranslationModel) translationChoice(width int, line string, active bool) string {
	if !active {
		return "  " + line
	}
	line = ansi.Truncate("› "+ansi.Strip(line), width, "…")
	return audioSelectionStyle(m.color, m.dark).Render(line)
}

func (m *terminalTranslationModel) setupKeys(field string) [][2]string {
	var action [2]string
	switch field {
	case "History":
		action = [2]string{"Enter", "open"}
	case "Source":
		action = [2]string{"↔", "input"}
	case "Start":
		action = [2]string{"Enter", "start"}
		if m.retrySetup {
			action[1] = "retry"
		}
	case "File":
		action = [2]string{"Tab", "complete"}
	case "Language":
		action = [2]string{"Enter", "languages"}
	case "Text":
		action = [2]string{"Enter", "edit"}
	}
	keys := [][2]string{action, {"↑↓", "move"}, {"Ctrl+S", "settings"}}
	if field == "Start" && m.form.source != translationText {
		keys = append(keys, [2]string{"P", "test sound"})
	}
	if field == "Source" && m.emptySetupInput() != "" {
		keys = append(keys, [2]string{"Enter", "edit"})
	}
	if field == "Language" {
		keys = append(keys, [2]string{"↔", "language"})
	}
	if m.shortcutKeyIsText() {
		return append(keys, [2]string{"Ctrl+C", "exit"})
	}
	return append(keys, [2]string{"Q", "exit"})
}
