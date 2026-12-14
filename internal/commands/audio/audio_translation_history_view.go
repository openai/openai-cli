package audio

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/audiomedia"
)

type terminalTranslationHistory struct {
	list            translationHistoryList
	choice          int
	loading         bool
	cancelLoad      context.CancelFunc
	recording       *translationHistoryRecording
	backAfterReplay bool
	note            string
}

type translationHistoryLoaded struct {
	history *terminalTranslationHistory
	list    translationHistoryList
	err     error
}

func (m *terminalTranslationModel) openTranslationHistory() tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	history := &terminalTranslationHistory{loading: true, cancelLoad: cancel}
	m.history = history
	folder := m.folder
	loaded := make(chan translationHistoryLoaded, 1)
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		list, err := listTranslationHistory(ctx, folder)
		loaded <- translationHistoryLoaded{history, list, err}
	}()
	return func() tea.Msg {
		select {
		case result := <-loaded:
			return result
		case <-ctx.Done():
			return nil
		}
	}
}

func (m *terminalTranslationModel) closeTranslationHistory() error {
	if m.history == nil {
		return nil
	}
	m.history.cancelLoad()
	err := m.closeTranslationHistoryRecording()
	m.history = nil
	return err
}

func (m *terminalTranslationModel) closeTranslationHistoryRecording() error {
	history := m.history
	m.transcript = nil
	history.backAfterReplay = false
	if history.recording == nil {
		return nil
	}
	err := history.recording.Close()
	history.recording = nil
	if err != nil {
		history.note = "Could not close this saved translation."
	}
	return err
}

func (m *terminalTranslationModel) translationHistoryKey(key string) tea.Cmd {
	if key == "esc" || key == "q" {
		_ = m.closeTranslationHistory()
		return nil
	}
	history := m.history
	if !m.translationUsable() || len(history.list.Items) == 0 {
		return nil
	}
	switch key {
	case "up":
		history.choice = max(0, history.choice-1)
	case "down":
		history.choice = min(len(history.list.Items)-1, history.choice+1)
	case "enter":
		history.note = ""
		recording, err := openTranslationHistory(m.ctx, m.folder, history.list.Items[history.choice])
		if err != nil {
			history.note = "Could not open this saved translation. Reopen History to refresh the list."
			return nil
		}
		history.recording = recording
		history.note = recording.Item.Warning
		m.openTranscript(!recording.Item.HasTranslation && recording.Item.HasOriginal)
		if m.transcript == nil {
			_ = m.closeTranslationHistoryRecording()
		}
	}
	return nil
}

func (m *terminalTranslationModel) playTranslationHistory() tea.Cmd {
	recording := m.history.recording
	if !recording.Item.AudioAvailable {
		return nil
	}
	if m.replayDone == nil {
		m.history.note = recording.Item.Warning
	}
	if m.replayDone != nil {
		m.cancelReplay()
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelReplay, m.replayDone = cancel, make(chan struct{})
	return m.runTranslationReplay(m.replayDone, func() error {
		pcm, err := recording.PCM()
		if err != nil {
			return err
		}
		return audiomedia.PlayPCMFrom(ctx, pcm, recording.Item.SampleRate, recording.Item.Channels, 0, nil)
	})
}

func (m *terminalTranslationModel) translationHistoryView(layout translationLayout) tea.View {
	history := m.history
	items := history.list.Items
	var footer [][2]string
	if len(items) > 1 {
		footer = append(footer, [2]string{"↑↓", "move"})
	}
	if len(items) > 0 {
		action := "read"
		if selected := items[history.choice]; !selected.HasOriginal && !selected.HasTranslation {
			action = "open"
		}
		footer = append(footer, [2]string{"Enter", action})
	}
	title := layout.title.Render("Translation History")
	back := [2]string{"Esc", "setup"}
	if m.finished {
		back[1] = "result"
	}
	if history.loading {
		return layout.panel([]string{title, layout.divider, layout.muted.Render("Reading saved translations…")},
			m.shortcuts(layout, 1, back), nil)
	}
	shortcuts := m.shortcuts(layout, 2, append(footer, back)...)
	count := layout.muted.Render(fmt.Sprintf("%d saved", len(items)))
	rows := []string{layout.heading(title, count), layout.divider}
	destination := layout.muted.Render("Folder  ") + ansi.Truncate(translationSaveFolderLabel(m.folder), layout.width-len("Folder  "), "…")
	note := history.note
	if note == "" && history.list.Malformed > 0 {
		note = fmt.Sprintf("Skipped %d unreadable exports.", history.list.Malformed)
	}
	if len(items) == 0 {
		if note == "" {
			rows = append(rows, layout.muted.Render("No saved translations."), layout.muted.Render("Press S after a session to save."))
		}
	} else {
		columns := layout
		columns.width -= 2      // Leave the selection marker its own cells.
		const detailsWidth = 19 // 9 audio cells, 2 spaces, 8 status cells.
		stamp, label := "2006-01-02 15:04", "Saved"
		previewWidth := columns.width - detailsWidth - len(stamp) - 4
		if previewWidth >= 12 {
			label = fmt.Sprintf("%-16s  Preview", label)
		} else if columns.width < 37 {
			stamp = "01-02 15:04"
		}
		rows = append(rows, "  "+columns.heading(layout.muted.Render(label), layout.muted.Render("    Audio  Status  ")))
		room := max(1, layout.height-len(rows)-len(shortcuts)-1)
		if note != "" {
			room = max(1, room-1)
		}
		start := min(max(0, len(items)-room), max(0, history.choice-room+1))
		for i := start; i < min(len(items), start+room); i++ {
			item := items[i]
			status, duration := "Partial", "—"
			if item.Complete {
				status = "Complete"
			}
			if item.AudioAvailable {
				length := terminalTranslationDuration(item.AudioBytes, item.SampleRate, item.Channels)
				duration = audioSeekClock(length.Round(time.Millisecond))
				if len(duration) > 9 {
					duration = ansi.Truncate(length.Truncate(time.Second).String(), 9, "…")
				}
			}
			stampValue := item.Created.Local().Format(stamp)
			left, marker := stampValue, "  "
			if i == history.choice {
				left, marker = layout.accent.Render(stampValue), layout.accent.Render("› ")
			}
			if previewWidth >= 12 && item.Preview != "" {
				preview := strings.Join(strings.Fields(audioHistoryCell(item.Preview)), " ")
				left += "  " + ansi.Truncate(preview, previewWidth, "…")
			}
			line := columns.heading(left, fmt.Sprintf("%9s  %-8s", duration, status))
			rows = append(rows, marker+line)
		}
	}
	if note != "" {
		rows = append(rows, layout.muted.Render(note))
	}
	rows = append(rows, destination)
	return layout.panel(rows, shortcuts, nil)
}
