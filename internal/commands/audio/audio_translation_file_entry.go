package audio

import (
	"context"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/readable"
)

const translationFileExample = "e.g. ~/Downloads/recording.wav"
const shortTranslationFileExample = "e.g. clip.wav"

func translationFilePrompt(width int) string {
	if width < len(translationFileExample) {
		return shortTranslationFileExample
	}
	return translationFileExample
}

// Each lookup owns a child context. Its identity also guards a reopened editor
// against a late result for the same prefix.
type translationPathCompletion struct {
	lookup  context.Context
	cancel  context.CancelFunc
	matches []string
	index   int
	hint    string
}

type translationPathMatches struct {
	lookup     context.Context
	matches    []string
	err        error
	backward   bool
	openFolder bool
}

func filePathEndsInSeparator(path string) bool {
	return len(path) > 0 && os.IsPathSeparator(path[len(path)-1])
}

func (m *terminalTranslationModel) applyFilePath(value string) {
	// An unchanged prefilled flag retains its literal filesystem spelling.
	if value != readable.InlineText(m.form.path) {
		m.form.path, m.form.pathEntered = value, true
		m.note, m.retrySetup = "", false
	}
}

func (c *translationPathCompletion) reset() {
	if c.cancel != nil {
		c.cancel()
	}
	*c = translationPathCompletion{}
}

func (m *terminalTranslationModel) completeFilePath(backward bool) tea.Cmd {
	c := &m.form.completion
	if len(c.matches) > 1 {
		step := 1
		if backward {
			step = -1
		}
		c.index = (c.index + step + len(c.matches)) % len(c.matches)
		m.form.editor.SetValue(c.matches[c.index])
		return nil
	}
	return m.lookupFilePaths(backward, false)
}

func (m *terminalTranslationModel) lookupFilePaths(backward, openFolder bool) tea.Cmd {
	c := &m.form.completion
	if c.lookup != nil {
		return nil
	}
	lookup, cancel := context.WithCancel(m.ctx)
	c.lookup, c.cancel, c.hint = lookup, cancel, ""
	path := m.form.editor.Value()
	return func() tea.Msg {
		matches, err := completeTranslationPath(lookup, path)
		return translationPathMatches{lookup: lookup, matches: matches, err: err, backward: backward, openFolder: openFolder}
	}
}

func (m *terminalTranslationModel) applyPathMatches(msg translationPathMatches) {
	c := &m.form.completion
	if c.lookup != msg.lookup || m.form.editor == nil {
		return
	}
	c.reset()
	switch {
	case msg.err != nil:
		c.hint = "Cannot read this folder."
	case len(msg.matches) == 0:
		c.hint = "No matching files or folders."
	case len(msg.matches) == 1 && !msg.openFolder:
		m.form.editor.SetValue(msg.matches[0])
	default:
		c.matches = msg.matches
		if msg.backward {
			c.index = len(msg.matches) - 1
		}
		m.form.editor.SetValue(c.matches[c.index])
	}
}

func (m *terminalTranslationModel) canTypeFilePath() bool {
	if m.started || m.form.source != translationFile || m.form.languagesOpen {
		return false
	}
	if m.form.editor == nil && (m.width < 40 || m.height < 16) {
		return false
	}
	field := m.fields()[m.form.row]
	return field == "Source" || field == "File"
}

func (m *terminalTranslationModel) fileEntryKey(msg tea.KeyPressMsg) bool {
	fileRow := m.fields()[m.form.row] == "File"
	if msg.Code == tea.KeyTab {
		return fileRow && msg.Mod == 0
	}
	if msg.Text == "" || msg.Mod & ^tea.ModShift != 0 {
		return false
	}
	// The input tabs accept navigation shortcuts. The file field accepts literal text.
	return fileRow || (msg.Text != "," && msg.Text != "L" && msg.Text != " ")
}

func (m *terminalTranslationModel) updateFileEntry(message tea.Msg) tea.Cmd {
	if m.width < 40 || m.height < 16 {
		if key, ok := message.(tea.KeyPressMsg); ok && key.Code == tea.KeyEscape {
			m.form.completion.reset()
			return m.updateField(key)
		}
		return nil
	}
	if m.form.editor == nil {
		replace := m.fields()[m.form.row] == "Source"
		m.openField("File")
		if replace {
			m.form.editor.SetValue("")
		}
	}
	c := &m.form.completion
	var text string
	switch msg := message.(type) {
	case tea.PasteMsg:
		text = msg.Content
	case tea.KeyPressMsg:
		text = msg.Text
		if text == "" {
			switch msg.Keystroke() {
			case "tab", "shift+tab":
				return m.completeFilePath(msg.Mod == tea.ModShift)
			case "up", "down":
				if len(c.matches) > 1 {
					return m.completeFilePath(msg.Code == tea.KeyUp)
				}
				c.reset()
				m.applyFilePath(m.form.editor.Value())
				m.form.editor = nil
				return m.setupKey(msg.Keystroke())
			case "enter", "ctrl+g":
				if c.lookup != nil {
					return nil
				}
				if filePathEndsInSeparator(m.form.editor.Value()) {
					c.reset()
					return m.lookupFilePaths(false, true)
				}
			}
		}
	}
	c.reset()
	if text != "" {
		if readable.InlineText(text) != text {
			c.hint = "Use a single line for the path."
			return nil
		}
		next, cmd := m.form.editor.Update(tea.PasteMsg{Content: text})
		*m.form.editor = next
		return cmd
	}
	return m.updateField(message)
}
