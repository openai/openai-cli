package audio

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

type translationOutputName string

// Only one lookup runs at a time. Playback can request an earlier refresh.
func (m *terminalTranslationModel) readOutputName(delay time.Duration) tea.Cmd {
	ctx, lookup, refresh := m.ctx, m.lookupOutput, m.refreshOutput
	if lookup == nil {
		return nil
	}
	return func() tea.Msg {
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return nil
			case <-refresh:
			case <-timer.C:
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		return translationOutputName(lookup(ctx))
	}
}

func (m *terminalTranslationModel) requestOutputName() {
	select {
	case m.refreshOutput <- struct{}{}:
	default:
	}
}

func (m *terminalTranslationModel) outputLabel() string {
	if m.outputName == "" {
		return "System default"
	}
	return m.outputName
}
