package listview

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/tidwall/gjson"
)

type listClipboard struct {
	write         func(context.Context, string) copyResult
	stop          context.CancelFunc
	notice        string
	quitAfterCopy bool
}

type copyResult struct {
	item      int
	control   string
	confirmed bool
	err       error
}

// Keep the terminal write on the event loop. The preview uses its own renderer.
func writeID(ctx context.Context, id string) (result copyResult) {
	write := terminal.ClipboardWriter(func(control string) { result.control = control })
	result.confirmed, result.err = write(ctx, id)
	return result
}

// Copy only the unambiguous resource ID, never a formatted cell, nested ID,
// or arbitrary text from a custom endpoint.
func recordID(item gjson.Result, field string) string {
	if field == "" || !item.IsObject() {
		return ""
	}
	var id string
	found := false
	item.ForEach(func(key, value gjson.Result) bool {
		if key.Str == field {
			if found || value.Type != gjson.String {
				id = ""
				return false
			}
			found, id = true, value.Str
		}
		return true
	})
	if strings.HasPrefix(id, "-") {
		return ""
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_.:/-", c)) {
			return ""
		}
	}
	return id
}

func (m *Model) canCopy() bool {
	return m.records.gutter && m.records.screen.id != "" && m.recordWidth() >= 3 && m.roomForRecords()
}

func (m *Model) copyID() tea.Cmd {
	id := m.records.screen.id
	if !m.canCopy() || m.clipboard.stop != nil {
		return nil
	}
	ctx, stop := context.WithCancel(m.opts.Context)
	m.clipboard.stop = stop
	m.clipboard.notice = "Copying…"
	item, write := m.records.screen.selected, m.clipboard.write
	done := make(chan copyResult, 1)
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		result := write(ctx, id)
		result.item = item
		done <- result
	}()
	return func() tea.Msg { return <-done }
}

func (m *Model) finishCopy(result copyResult) tea.Cmd {
	// In full screen, let Tea process the control before acknowledging the
	// request. A quick q must not overtake the clipboard command.
	if result.control != "" && m.records.mode == recordBrowser {
		control := result.control
		result.control = ""
		return tea.Sequence(tea.Raw(control), func() tea.Msg { return result })
	}
	m.clipboard.stop()
	m.clipboard.stop = nil
	if result.control != "" {
		// Tea's output goes to io.Discard during the inline preview.
		if _, err := m.opts.Stdout.Write([]byte(result.control)); err != nil {
			m.err = err
			return m.quit()
		}
	}
	if m.clipboard.quitAfterCopy {
		return m.quit()
	}
	if result.item != m.records.screen.selected || !m.canCopy() {
		return nil
	}
	switch {
	case result.err != nil:
		m.clipboard.notice = "Copy failed"
	case result.confirmed:
		m.clipboard.notice = "ID copied"
	default:
		m.clipboard.notice = "Copy requested"
	}
	return nil
}

func (m *Model) selectRecord(item int) {
	f := &m.records
	f.screen.selected = item
	f.screen.id = recordID(f.items[item], m.opts.IDField)
	m.clipboard.notice = ""
}

func (m *Model) markedContent() string {
	s := &m.records.screen
	if !m.records.gutter || m.recordWidth() < 3 {
		return s.content
	}
	lines := strings.Split(s.content, "\n")
	// A pinned table heading has no record. Wrapped labels can have many
	// physical rows for a single record. Mark only its first visible line.
	offset := len(lines) - len(s.rows)
	for i, line := range lines {
		row := i - offset
		if row >= 0 && s.rows[row].item == s.selected && (row == 0 || s.rows[row-1].item != s.selected) {
			lines[i] = m.opts.Style.Label("> ") + line
		} else {
			lines[i] = "  " + line
		}
	}
	return strings.Join(lines, "\n")
}
