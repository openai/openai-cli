package audio

import (
	"math"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func (m *terminalTranslationModel) translationAudioRows(layout translationLayout, budget int) []string {
	if budget < 1 || layout.width < 3 || m.form.source == translationText {
		return nil
	}
	duration := terminalTranslationDuration(m.state.AudioBytes, m.state.SampleRate, m.state.Channels)
	clock := layout.muted.Render("Waiting for audio")
	if m.state.SilenceOnly {
		clock = layout.muted.Render("No speech yet")
	} else if duration > 0 {
		clock = layout.muted.Render(audioSeekClock(duration.Round(time.Millisecond)) + " received")
	}
	label := "Translated audio"
	marker := -1
	if m.finished {
		duration = m.result.duration()
		if duration == 0 {
			return nil
		}
		position := m.translationPlayPosition(duration)
		marker = int(math.Round(float64(position) / float64(duration) * float64(layout.width-1)))
		clock = layout.accent.Render(audioSeekClock(position.Round(time.Millisecond))) + layout.muted.Render(" / "+audioSeekClock(duration.Round(time.Millisecond)))
		if m.replayDone != nil {
			label = "Playing translation"
		}
	} else if m.stopping {
		// The service may still send silence after capture ends.
		clock = ""
	} else if !m.options.Listen {
		label = "Playback off"
	}
	// Share the heading when possible. Narrow players keep a full-width clock below the rail.
	inlineClock := len(label)+2+ansi.StringWidth(clock) <= layout.width
	if !inlineClock && budget < 3 {
		label = "Audio"
		inlineClock = true
	}
	header := layout.title.Render(label)
	waveBudget := budget - 3 // label, rail and clock
	if inlineClock {
		clock = ansi.Truncate(clock, max(1, layout.width-len(label)-1), "…")
		if m.outputName != "" && (m.finished || m.options.Listen) {
			output := " · " + m.outputName
			if ansi.StringWidth(label+output)+2+ansi.StringWidth(clock) <= layout.width {
				header += layout.muted.Render(output)
			}
		}
		header = layout.heading(header, clock)
		waveBudget++
	}
	rows := []string{header}
	rows = append(rows, m.translationWaveformRows(layout, waveBudget, marker)...)
	if budget > 1 {
		rows = append(rows, audioTimelineRail(layout.width, marker, m.resultColor("#BAC4D8", "#51566B"), m.resultColor("#157656", "#51C89D")))
	}
	if !inlineClock {
		rows = append(rows, clock)
	}
	return rows
}

func (m *terminalTranslationModel) translationPlayPosition(duration time.Duration) time.Duration {
	position := m.seekPosition
	if m.replayDone != nil {
		position = time.Duration(m.replayPosition.Load())
	}
	return min(duration, max(0, position))
}

func (m *terminalTranslationModel) translationWaveformRows(layout translationLayout, budget, marker int) []string {
	if budget < 3 {
		return nil
	}
	maxHeight := 5
	if layout.expanded {
		maxHeight = 7
	}
	height := min(maxHeight, budget)
	if height%2 == 0 {
		height--
	}
	if len(m.state.Peaks) == 0 {
		return make([]string, height)
	}
	// A fixed display curve keeps quiet speech visible without rescaling earlier bars.
	peaks := make([]float64, len(m.state.Peaks))
	for i, peak := range m.state.Peaks {
		peaks[i] = math.Sqrt(peak)
	}
	wave, levels := measuredAudioWaveformRows(peaks, layout.width, height, marker, true, 1)
	connectWaveformAxis(wave, marker)
	return audioHairlineRows(wave, marker, levels, m.color, m.resultColor)
}
