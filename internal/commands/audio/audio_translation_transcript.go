package audio

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/readable"
)

// Page the same sealed files used by Save. Remember offsets without retaining past page text.
type translationTranscript struct {
	original bool
	reader   *io.SectionReader
	starts   []int64
	next     int64
	rows     []string
}

func (m *terminalTranslationModel) openTranscript(original bool) {
	name := "translation.txt"
	if original {
		name = "original.txt"
	}
	var reader *io.SectionReader
	var err error
	if m.history != nil {
		reader, err = m.history.recording.Reader(name)
		if err != nil {
			m.history.note = "Could not read this saved transcript."
			return
		}
	} else {
		reader, err = m.result.stage.reader(name)
	}
	if err != nil {
		m.lastErr, m.note = err, err.Error()
		m.transcript = nil
		return
	}
	m.transcript = &translationTranscript{original: original, reader: reader, starts: []int64{0}}
	m.readTranscript()
}

func (m *terminalTranslationModel) readTranscript() {
	p := m.transcript
	start := p.starts[len(p.starts)-1]
	layout := m.translationLayout()
	// Reserve paging controls before the reader knows where this page ends.
	room := layout.height - 2 - len(m.transcriptFooter(layout, true))
	if m.history != nil {
		room--
	}
	rows := max(1, min(100, room))
	reader := bufio.NewReader(io.NewSectionReader(p.reader, start, p.reader.Size()-start))
	p.rows, p.next = nil, start
	var row strings.Builder
	cells := 0
	for len(p.rows) < rows && p.next < p.reader.Size() {
		r, n, err := reader.ReadRune()
		if err != nil {
			if m.history != nil {
				m.history.note = "Could not read this saved transcript page."
				p.next = p.reader.Size()
				return
			}
			m.note = "Could not read this transcript page."
			m.lastErr = audioFailure(m.note, err)
			m.transcript = nil
			return
		}
		if r == '\n' {
			p.rows = append(p.rows, row.String())
			row.Reset()
			cells = 0
		} else {
			safe := readable.Text(string(r))
			if r == '\t' {
				safe = "    "
			}
			w := ansi.StringWidth(safe)
			// Bound each display fragment, even for unbroken runs of zero-width characters.
			if (cells+w > layout.width || row.Len() >= 32*1024) && row.Len() > 0 {
				p.rows = append(p.rows, row.String())
				row.Reset()
				cells = 0
				if len(p.rows) == rows {
					break
				}
			}
			row.WriteString(safe)
			cells += w
		}
		p.next += int64(n)
	}
	if row.Len() > 0 {
		p.rows = append(p.rows, row.String())
	}
}

func (m *terminalTranslationModel) transcriptKey(key string) tea.Cmd {
	p := m.transcript
	switch key {
	case "esc", "t", "q":
		if m.history == nil {
			m.transcript = nil
		} else if m.replayDone != nil {
			m.history.backAfterReplay = true
			m.cancelReplay()
		} else {
			_ = m.closeTranslationHistoryRecording()
		}
	case "p":
		if m.history != nil && m.translationUsable() {
			return m.playTranslationHistory()
		}
	case "tab", "shift+tab", "left", "right":
		m.openTranscript(!p.original)
	case "down", "pgdown", "space":
		if p.next < p.reader.Size() {
			p.starts = append(p.starts, p.next)
			m.readTranscript()
		}
	case "up", "pgup":
		if len(p.starts) > 1 {
			p.starts = p.starts[:len(p.starts)-1]
			m.readTranscript()
		}
	}
	return nil
}

func (m *terminalTranslationModel) transcriptView(l translationLayout) tea.View {
	p := m.transcript
	name := "Translation"
	if p.original {
		name = "Original"
	}
	canPage := len(p.starts) > 1 || p.next < p.reader.Size()
	header := l.title.Render(name)
	if canPage {
		header = l.heading(header, l.muted.Render(fmt.Sprintf("Page %d", len(p.starts))))
	}
	rows := []string{header, l.divider}
	if p.reader.Size() == 0 {
		rows = append(rows, l.muted.Render("No captions for this track."))
	}
	rows = append(rows, p.rows...)
	if m.history != nil && m.history.note != "" {
		rows = append(rows, l.muted.Render(m.history.note))
	}
	return l.panel(rows, m.transcriptFooter(l, canPage), nil)
}

func (m *terminalTranslationModel) transcriptFooter(l translationLayout, canPage bool) []string {
	var keys [][2]string
	if m.history != nil && m.history.recording.Item.AudioAvailable {
		action := "play"
		if m.replayDone != nil {
			action = "stop"
		}
		keys = append(keys, [2]string{"P", action})
	}
	if canPage {
		keys = append(keys, [2]string{"↑↓", "page"})
	}
	canSwitch := true
	if m.history != nil {
		item := m.history.recording.Item
		canSwitch = item.HasOriginal
		if m.transcript.original {
			canSwitch = item.HasTranslation
		}
	}
	if canSwitch {
		keys = append(keys, [2]string{"Tab", "switch track"})
	}
	back := [2]string{"Esc", "result"}
	if m.history != nil {
		back[1] = "history"
	}
	return m.shortcuts(l, 2, append(keys, back)...)
}
