package audio

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/readable"
)

type terminalTextTranslator func(context.Context, string, string, string) (translationTextResult, error)

type translationSource int

const (
	translationMicrophone translationSource = iota
	translationFile
	translationText
)

var translationSources = [...]string{"Microphone", "Audio file", "Typed text"}
var translationLanguages = []string{"zh", "en", "fr", "de", "hi", "id", "it", "ja", "ko", "pt", "ru", "es", "vi"}

func translationLanguageColumnRows() int {
	return (len(translationLanguages) + 1) / 2
}

type terminalTranslationForm struct {
	source                      translationSource
	row                         int
	settingsOpen, languagesOpen bool
	modelsExpanded              bool
	settingsReturnRow           int
	settingsReturnEditor        *textarea.Model
	languageIndex               int
	text, path, textModel       string
	workingDir                  string
	pathEntered                 bool
	editor                      *textarea.Model
	completion                  translationPathCompletion
}

func (m *terminalTranslationModel) fields() []string {
	if m.form.settingsOpen {
		fields := []string{"Save folder", "Microphone", "Playback", "Noise reduction", "Models"}
		if m.form.modelsExpanded {
			fields = append(fields, "Audio model", "Transcription", "Text model")
		}
		return fields
	}
	rows := []string{"Language", "Source"}
	switch m.form.source {
	case translationFile:
		rows = append(rows, "File")
	case translationText:
		rows = append(rows, "Text")
	}
	if m.emptySetupInput() == "" {
		rows = append(rows, "Start")
	}
	return append(rows, "History")
}

func (m *terminalTranslationModel) openSettings() {
	m.requestOutputName()
	if m.form.completion.lookup != nil {
		m.form.completion.reset()
	}
	m.form.settingsReturnRow, m.form.settingsReturnEditor = m.form.row, m.form.editor
	m.form.modelsExpanded = false
	m.form.settingsOpen, m.form.row, m.form.editor = true, 0, nil
}

func (m *terminalTranslationModel) closeSettings() {
	m.form.settingsOpen = false
	m.form.row, m.form.editor = m.form.settingsReturnRow, m.form.settingsReturnEditor
	m.form.settingsReturnEditor = nil
	if m.form.editor != nil {
		m.sizeTranslationEditor(m.form.editor)
	}
}

func (m *terminalTranslationModel) focusSetupAction() {
	m.form.settingsOpen = false
	field := m.emptySetupInput()
	if field == "" {
		field = "Start"
	}
	m.form.row = slices.Index(m.fields(), field)
}

func (m *terminalTranslationModel) emptySetupInput() string {
	switch {
	case m.form.source == translationText && strings.TrimSpace(m.form.text) == "":
		return "Text"
	case m.form.source == translationFile && (strings.TrimSpace(m.form.path) == "" ||
		m.form.pathEntered && filePathEndsInSeparator(m.form.path)):
		return "File"
	default:
		return ""
	}
}

func (m *terminalTranslationModel) setupAction() string {
	if m.retrySetup {
		return "Retry translation"
	}
	switch m.form.source {
	case translationText:
		return "Translate text"
	case translationFile:
		return "Translate file"
	default:
		return "Start microphone"
	}
}

func (m *terminalTranslationModel) editableField(field string) *string {
	switch field {
	case "File":
		return &m.form.path
	case "Text":
		return &m.form.text
	case "Text model":
		return &m.form.textModel
	case "Audio model":
		return &m.options.Config.Model
	case "Transcription":
		return &m.options.Config.TranscriptionModel
	case "Microphone":
		return &m.options.Device
	case "Save folder":
		return &m.folder
	}
	return nil
}

func (m *terminalTranslationModel) fieldValue(field string) string {
	onOff := func(enabled bool) string {
		if enabled {
			return "On"
		}
		return "Off"
	}
	switch field {
	case "Source":
		return translationSources[m.form.source]
	case "Save folder":
		return translationSaveFolderLabel(m.folder)
	case "Language":
		return audiolive.LanguageName(m.options.Config.Language)
	case "Playback":
		return onOff(m.options.Listen)
	case "Noise reduction":
		return onOff(m.options.Config.NoiseReduction)
	}
	value := *m.editableField(field)
	if field == "File" {
		return readable.InlineText(value)
	}
	if value != "" {
		return strings.Join(strings.Fields(readable.Text(value)), " ")
	}
	switch field {
	case "Microphone":
		return "System default"
	}
	return "Default"
}

func (m *terminalTranslationModel) openField(field string) tea.Cmd {
	edit := textarea.New()
	edit.CharLimit = 0
	edit.MaxHeight = 0
	edit.KeyMap.Paste.SetEnabled(false)
	edit.KeyMap.CopySelection.SetEnabled(false)
	edit.SetVirtualCursor(false)
	edit.ShowLineNumbers, edit.Prompt = false, ""
	_, muted, accent := m.styles()
	var styles textarea.Styles
	styles.Focused.Placeholder = muted
	styles.Focused.Selection = accent
	edit.SetStyles(styles)
	m.form.row = slices.Index(m.fields(), field)
	value := readable.Text(*m.editableField(field))
	switch field {
	case "File":
		value = readable.InlineText(m.form.path)
		edit.KeyMap.InsertNewline.SetEnabled(false)
	case "Text":
		edit.Placeholder = "Type or paste text to translate"
	}
	edit.SetValue(value)
	m.sizeTranslationEditor(&edit)
	m.form.editor = &edit
	return edit.Focus()
}

func (m *terminalTranslationModel) updateField(message tea.Msg) tea.Cmd {
	edit := m.form.editor
	field := m.fields()[m.form.row]
	switch msg := message.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc":
			m.form.editor = nil
			return nil
		case "enter", "ctrl+g":
			value := edit.Value()
			if field != "Text" && strings.ContainsAny(value, "\n\r\t") {
				m.note = "Enter a single line for this setting."
				return nil
			}
			if field == "File" {
				m.applyFilePath(value)
			} else {
				*m.editableField(field) = value
			}
			m.form.editor, m.note, m.retrySetup = nil, "", false
			if field == "File" || field == "Text" {
				m.focusSetupAction()
			}
			if msg.String() == "ctrl+g" {
				return m.startTranslation()
			}
			return nil
		case "alt+enter":
			if field != "Text" {
				return nil
			}
			message = tea.PasteMsg{Content: "\n"}
		default:
			msg.Text = readable.Text(msg.Text)
			message = msg
		}
	case tea.PasteMsg:
		message = tea.PasteMsg{Content: readable.Text(audioEditorText(msg.Content))}
	}
	next, cmd := edit.Update(message)
	*edit = next
	return cmd
}

func (m *terminalTranslationModel) setupKey(key string) tea.Cmd {
	fields := m.fields()
	field := fields[m.form.row]
	step := 1
	if key == "left" || key == "up" || key == "shift+tab" {
		step = -1
	}
	if m.form.languagesOpen {
		switch key {
		case "esc":
			m.form.languagesOpen = false
		case "up", "down", "tab", "shift+tab":
			m.form.languageIndex = (m.form.languageIndex + len(translationLanguages) + step) % len(translationLanguages)
		case "left", "right":
			index := m.form.languageIndex + step*translationLanguageColumnRows()
			if index >= 0 && index < len(translationLanguages) {
				m.form.languageIndex = index
			}
		case "enter":
			m.options.Config.Language = translationLanguages[m.form.languageIndex]
			m.form.languagesOpen = false
			if m.form.settingsOpen {
				m.closeSettings()
			}
			if m.form.editor == nil {
				m.focusSetupAction()
			}
		}
		return nil
	}
	if m.form.settingsOpen && key == "esc" {
		m.closeSettings()
		return nil
	}
	if key == "p" && (field == "Playback" || (field == "Start" && m.form.source != translationText)) {
		return m.testSpeakers()
	}
	if key == "," && !m.form.settingsOpen && field != "File" {
		m.openSettings()
		return nil
	}
	if field == "Models" {
		switch key {
		case "enter", "space":
			m.form.modelsExpanded = !m.form.modelsExpanded
			return nil
		case "left", "right":
			m.form.modelsExpanded = key == "right"
			return nil
		}
	}
	if key == "l" || (key == "enter" && field == "Language") {
		m.form.languagesOpen = true
		m.form.languageIndex = max(0, slices.Index(translationLanguages, m.options.Config.Language))
		return nil
	}
	switch key {
	case "tab", "down", "shift+tab", "up":
		m.form.row = (m.form.row + len(fields) + step) % len(fields)
	case "left", "right", "space":
		switch field {
		case "Source", "Start":
			m.form.source = translationSource((int(m.form.source) + len(translationSources) + step) % len(translationSources))
			m.form.row = slices.Index(fields, "Source")
			m.note, m.retrySetup = "", false
		case "Language":
			i := slices.Index(translationLanguages, m.options.Config.Language)
			m.options.Config.Language = translationLanguages[(i+len(translationLanguages)+step)%len(translationLanguages)]
		case "Playback":
			m.options.Listen = !m.options.Listen
		case "Noise reduction":
			m.options.Config.NoiseReduction = !m.options.Config.NoiseReduction
		}
	case "enter":
		switch field {
		case "Playback":
			m.options.Listen = !m.options.Listen
		case "Noise reduction":
			m.options.Config.NoiseReduction = !m.options.Config.NoiseReduction
		case "Source":
			if input := m.emptySetupInput(); input != "" {
				return m.openField(input)
			}
			m.focusSetupAction()
		case "History":
			return m.openTranslationHistory()
		case "Start":
			return m.startTranslation()
		default:
			return m.openField(field)
		}
	case "ctrl+g":
		return m.startTranslation()
	}
	return nil
}

// A typed translation uses the same private caption files and explicit Save action as an audio session.
func runTerminalText(ctx context.Context, translate terminalTextTranslator, text, language, model string) (terminalTranslationResult, terminalTranslationUpdate) {
	start := time.Now()
	response, err := translate(ctx, text, audiolive.LanguageName(language), model)
	if ctx.Err() != nil {
		return terminalTranslationResult{Err: ctx.Err()}, terminalTranslationUpdate{State: "Stopped"}
	}
	state := terminalTranslationUpdate{State: "finished", Original: terminalTranslationTail("", text), Latency: time.Since(start), HasLatency: err == nil, InputTokens: response.InputTokens, OutputTokens: response.OutputTokens}
	result := terminalTranslationResult{Err: err}
	if err != nil {
		return result, state
	}
	state.Translation = terminalTranslationTail("", response.Text)
	stage, err := newTerminalTranslationStage()
	if err == nil {
		result.stage, result.Directory = stage, stage.directory
		result.OriginalPath = filepath.Join(stage.directory, stage.names[1])
		result.TranslationPath = filepath.Join(stage.directory, stage.names[2])
		_, err = stage.files[1].WriteString(text)
		if err == nil {
			_, err = stage.files[2].WriteString(response.Text)
		}
		if closeErr := stage.finish(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		result.Err = audioFailure("Could not retain the translated text. Check temporary-folder access.", err)
	}
	result.Complete = result.Err == nil
	return result, state
}

func (m *terminalTranslationModel) metricSummary() string {
	var parts []string
	if m.state.HasLatency {
		label := "First caption gap"
		if m.form.source == translationText {
			label = "Response time"
		}
		parts = append(parts, fmt.Sprintf("%s %d ms", label, m.state.Latency.Milliseconds()))
	}
	if m.state.InputTokens != nil {
		parts = append(parts, fmt.Sprintf("Input %d tokens", *m.state.InputTokens))
	}
	if m.state.OutputTokens != nil {
		parts = append(parts, fmt.Sprintf("Output %d tokens", *m.state.OutputTokens))
	}
	if m.state.InputTokens == nil && m.state.OutputTokens == nil && m.state.Tokens > 0 {
		parts = append(parts, fmt.Sprintf("Total %d tokens", m.state.Tokens))
	}
	return strings.Join(parts, "  ")
}
