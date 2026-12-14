package audio

import (
	"context"

	tea "charm.land/bubbletea/v2"
)

type audioCommandClipboard struct {
	write   func(context.Context, string) (confirmed bool, err error)
	pending bool
	notice  string
}

func (m *audioWorkbench) copyCommand() tea.Cmd {
	if m.clipboard.pending || m.clipboard.write == nil {
		return nil
	}
	raw, ok := m.rawCommand()
	if !ok {
		return nil
	}
	m.clipboard.pending, m.clipboard.notice = true, "Copying…"
	write := m.clipboard.write
	return m.workers.command(m.ctx, func(ctx context.Context) audioWorkMessage {
		confirmed, err := write(ctx, raw)
		return audioWorkMessage{kind: "copy-command", clipboardConfirmed: confirmed, err: err}
	})
}
