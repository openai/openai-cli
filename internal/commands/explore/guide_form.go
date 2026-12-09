package explore

import (
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/forminput"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/terminal"
)

type guideEntry struct {
	guideField
	input forminput.Editor
}

type guideAction int

const (
	guideCancel guideAction = iota
	guidePrint
	guideRun
)

type guideForm struct {
	fields                 []guideEntry
	active                 int
	base, secrets          []string
	launcher, shell, title string
	width, height          int
	readSize               func() (int, int, error)
	notice                 string
	// Freeze the arguments and their matching preview together until edited.
	argv        []string
	preview     string
	offset      int
	revision    int
	confirmable bool
	action      guideAction
	done        bool
}

func newGuide(fields []guideField, path, opts []string, launcher, shell string) *guideForm {
	m := &guideForm{title: strings.Join(path, " "), base: append(opts, path...), launcher: launcher, shell: shell}
	for _, f := range fields {
		m.fields = append(m.fields, guideEntry{guideField: f})
	}
	return m
}

type guideSizeTick struct{}
type guideReviewReady int

// Discard queued confirmation keys while the renderer switches to review.
// Resizing or moving to another page invalidates any outstanding timer.
func (m *guideForm) showReview() tea.Cmd {
	m.revision++
	m.confirmable = false
	if m.preview == "" || m.offset != m.lastOffset() || m.width < 40 || m.height < 12 {
		return nil
	}
	revision := m.revision
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return guideReviewReady(revision) })
}

func (m *guideForm) Init() tea.Cmd {
	if runtime.GOOS == "windows" {
		return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return guideSizeTick{} })
	}
	return nil
}

func (m *guideForm) ready() bool {
	if m.readSize != nil {
		w, h, err := m.readSize()
		if err != nil || w != m.width || h != m.height {
			return false
		}
	}
	return m.width >= 40 && m.height >= 12
}

func (m *guideForm) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.done {
		return m, nil
	}
	switch key := msg.(type) {
	case guideReviewReady:
		if int(key) == m.revision && m.preview != "" {
			m.confirmable = true
		}
	case guideSizeTick:
		w, h, err := m.readSize()
		if err == nil && w > 0 && h > 0 && (w != m.width || h != m.height) {
			return m, tea.Batch(m.Init(), func() tea.Msg { return tea.WindowSizeMsg{Width: w, Height: h} })
		}
		return m, m.Init()
	case tea.WindowSizeMsg:
		if key.Width != m.width || key.Height != m.height {
			m.offset = 0
			m.width, m.height = key.Width, key.Height
			return m, m.showReview()
		}
	case tea.PasteMsg:
		if m.preview == "" && m.width >= 40 && m.height >= 12 {
			m.insert(key.Content)
		}
	case tea.KeyPressMsg:
		name := key.String()
		if name == "ctrl+c" || name == "esc" && m.preview == "" {
			m.done = true
			return m, tea.Quit
		}
		if name == "esc" {
			m.preview, m.argv, m.notice, m.offset = "", nil, "", 0
			return m, m.showReview()
		}
		if m.width < 40 || m.height < 12 {
			return m, nil
		}
		if m.preview != "" {
			previous := m.offset
			switch name {
			case "up":
				m.offset = max(0, m.offset-1)
			case "down":
				m.offset = min(m.lastOffset(), m.offset+1)
			case "enter", "ctrl+s":
				if !m.confirmable || key.IsRepeat || !m.ready() || m.offset != m.lastOffset() {
					return m, nil
				}
				m.done, m.action = true, guidePrint
				if name == "ctrl+s" {
					m.action = guideRun
				}
				return m, tea.Quit
			}
			if previous != m.offset {
				return m, m.showReview()
			}
			return m, nil
		}
		m.edit(key)
		if m.preview != "" {
			return m, m.showReview()
		}
	}
	return m, nil
}

func (m *guideForm) edit(key tea.KeyPressMsg) {
	field := &m.fields[m.active]
	e := &field.input
	m.notice = ""
	switch key.String() {
	case "ctrl+r":
		if !key.IsRepeat && m.ready() {
			m.review()
		}
	case "up", "shift+tab":
		m.active = (m.active + len(m.fields) - 1) % len(m.fields)
	case "down", "enter", "tab":
		m.active = (m.active + 1) % len(m.fields)
	case "ctrl+t":
		if len(field.choices) == 0 {
			return
		}
		next := (slices.Index(field.choices, string(e.Text)) + 1) % len(field.choices)
		e.Clear()
		m.insert(field.choices[next])
	case "ctrl+n":
		if field.repeatable && len(e.Text) > 0 && !key.IsRepeat {
			copyField := field.guideField
			copyField.required = false
			m.active++
			m.fields = slices.Insert(m.fields, m.active, guideEntry{guideField: copyField})
		}
	case "left":
		e.Move(-1)
	case "right":
		e.Move(1)
	case "home", "ctrl+a":
		e.LineStart()
	case "end", "ctrl+e":
		e.LineEnd()
	case "backspace":
		e.Backspace()
	case "delete":
		e.Delete()
	case "ctrl+w":
		e.DeleteWordBefore()
	case "ctrl+u":
		e.Clear()
	default:
		if key.Text != "" {
			m.insert(key.Text)
		}
	}
	// Removing a separator can join two fragments into a credential.
	if requestconfig.ContainsCredential(string(e.Text), m.secrets) {
		e.Clear()
		m.notice = "Keep credentials out of guided input."
	}
}

func (m *guideForm) insert(text string) {
	if _, control := terminal.QuoteProperties(text); control || !utf8.ValidString(text) {
		m.notice = "Use a single line without control characters."
		return
	}
	e := &m.fields[m.active].input
	before := e.Cursor
	e.Insert(text)
	if requestconfig.ContainsCredential(string(e.Text), m.secrets) {
		e.Text = slices.Delete(e.Text, before, e.Cursor)
		e.Cursor = before
		m.notice = "Keep credentials out of guided input."
		return
	}
	m.notice = ""
}

func (m *guideForm) review() {
	provided := make(map[string]bool)
	structured := make(map[string]bool)
	hasFile := false
	for _, field := range m.fields {
		if len(field.input.Text) != 0 {
			provided[field.name] = true
			if field.structuredFor != "" {
				structured[field.structuredFor] = true
			}
			hasFile = hasFile || field.requestFile
		}
	}
	for i, field := range m.fields {
		value := string(field.input.Text)
		switch {
		case provided[field.name] && structured[field.name]:
			m.notice = "Choose either " + field.label() + " or " + field.label() + "-structured."
		case field.required && !provided[field.name] && !structured[field.name] && !(field.fromRequest && hasFile):
			m.notice = "Enter a value for " + field.label() + "."
		case field.boolean && value != "" && value != "true" && value != "false":
			m.notice = "Enter true or false, or clear this flag."
		case requestconfig.ContainsCredential(value, m.secrets):
			m.notice = "Keep credentials out of guided input."
		default:
			continue
		}
		m.active = i
		return
	}
	args := guideArguments(m.base, m.fields)
	line := terminal.FormatCommand(args, m.shell)
	if line == "" || m.launcher == "" {
		m.notice = "Cannot quote this command for your shell."
		return
	}
	m.argv = args
	m.preview = m.launcher + strings.TrimPrefix(line, "openai")
}

func (m *guideForm) previewLines() []string {
	return strings.Split(ansi.Hardwrap(m.preview, max(1, m.width-5), true), "\n")
}

func (m *guideForm) lastOffset() int {
	return max(0, len(m.previewLines())-(m.height-8))
}
