package images

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/forminput"
)

func (m *imagePicker) inputTitle() string {
	switch m.field {
	case "width":
		return "Width (px)"
	case "height":
		return "Height (px)"
	case "exact-model":
		return "Image model ID"
	case "svg-model":
		return "SVG author model ID"
	case "compression":
		return "Compression (0–100%)"
	case "duration":
		return "Frame duration (ms)"
	}
	return "Value"
}

func (m *imagePicker) beginSetting(field string) {
	m.field = field
	value := m.value(field)
	switch field {
	case "width", "height":
		w, h, _ := strings.Cut(m.settings.editableSize(), "x")
		value = w
		if field == "height" {
			value = h
		}
	case "exact-model":
		value = m.settings.model
	}
	m.settingInput = forminput.Editor{Text: []rune(value), Cursor: len([]rune(value))}
	m.page, m.focus, m.selected = "input", "setting", 0
	m.setNote("", imageSecondary)
}

func (m *imagePicker) insertSetting(value string) {
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		m.setNote("Enter one line.", imageWarning)
		return
	}
	m.settingInput.Insert(value)
}

func (m *imagePicker) inputRows() []imagePickerRow {
	display := append([]rune(nil), m.settingInput.Text...)
	display = append(display, 0)
	i := m.settingInput.Cursor
	copy(display[i+1:], display[i:])
	display[i] = '│'
	value, _ := imagePickerEditLine(display, i, max(8, m.width/3))
	return []imagePickerRow{{label: value}}
}

func (m *imagePicker) editSetting(key tea.KeyPressMsg) {
	e := &m.settingInput
	switch key.String() {
	case "enter":
		value := string(e.Text)
		switch m.field {
		case "width", "height":
			if !m.changeDimension(m.field, value) {
				m.setNote("Use a multiple of 16 from 16 to 3840.", imageWarning)
				return
			}
		case "exact-model":
			if !studioModelID(value) {
				m.setNote("Enter a valid model ID.", imageWarning)
				return
			}
			m.field = "model"
			m.apply(value)
			m.field = "exact-model"
		case "svg-model":
			if value != "" && !studioModelID(value) {
				m.setNote("Enter a model ID, or leave it empty for the API default.", imageWarning)
				return
			}
			m.settings.SVGModel = value
			if value == "" {
				m.settings.SVGEffort = ""
			}
		case "duration":
			if value != "" && !studioInt(value, 20, -1) {
				m.setNote("Enter at least 20 ms, or leave it empty for the default.", imageWarning)
				return
			}
			m.settings.FrameDuration = value
		case "compression":
			if value != "" && !studioInt(value, 0, 100) {
				m.setNote("Enter 0 through 100, or leave it empty for the default.", imageWarning)
				return
			}
			m.settings.Compression = value
		}
		m.commandOffset = 0
		m.leaveSetting()
	case "esc":
		m.leaveSetting()
	case "left":
		e.Move(-1)
	case "right":
		e.Move(1)
	case "home", "ctrl+a":
		e.Cursor = 0
	case "end", "ctrl+e":
		e.Cursor = len(e.Text)
	case "ctrl+u":
		e.DeleteBefore()
	case "backspace":
		e.Backspace()
	case "delete":
		e.Delete()
	default:
		if key.Text != "" {
			m.insertSetting(key.Text)
		}
	}
}

func (m *imagePicker) leaveSetting() {
	id := m.field
	m.focus, m.selected = "options", 0
	m.page = "more"
	switch id {
	case "width", "height":
		m.page = "dimensions"
	case "exact-model":
		m.page = "choose"
		m.field = "model"
	}
	for i, row := range m.rows() {
		if row.id == id {
			m.selected = i
			break
		}
	}
	m.setNote("", imageSecondary)
}
