package audio

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/audiomedia"
	"github.com/stretchr/testify/require"
)

func TestTranslationWaveformKeepsLiveAmplitudeScale(t *testing.T) {
	m := &terminalTranslationModel{state: terminalTranslationUpdate{Peaks: []float64{0, .18, .09, 0, 0, .35}}}
	layout := translationLayout{width: 8}
	before := m.translationWaveformRows(layout, 3, -1)
	require.Len(t, before, 3)
	require.NotContains(t, strings.Join(before, ""), "┃")
	require.Contains(t, before[1], "─")
	m.state.Peaks[5] = 1
	after := m.translationWaveformRows(layout, 3, -1)
	for i, row := range after {
		require.Equal(t, []rune(before[i])[:6], []rune(row)[:6])
	}
	require.NotEqual(t, before, after)
	require.Empty(t, m.translationWaveformRows(layout, 2, -1))
	layout.expanded = true
	require.Len(t, m.translationWaveformRows(layout, 8, -1), 7)
}

func TestTranslationWaveformUsesLiveSnapshotDuringResultHandoff(t *testing.T) {
	m := &terminalTranslationModel{state: terminalTranslationUpdate{Peaks: []float64{0, .7, .4}}}
	published := make(chan struct{})
	go func() {
		m.result = terminalTranslationResult{AudioBytes: 48000, SampleRate: 24000, Channels: 1}
		close(published)
	}()
	rows := m.translationWaveformRows(translationLayout{width: 12}, 3, -1)
	<-published
	require.Len(t, rows, 3)
	require.NotContains(t, strings.Join(rows, ""), "┃")
}

func TestTranslationWaveformMarksReplayStartAtBothEndpoints(t *testing.T) {
	m := &terminalTranslationModel{
		width: 122, height: 32, started: true, finished: true,
		state:  terminalTranslationUpdate{Peaks: []float64{0, .7, 0, .4, 0}},
		result: terminalTranslationResult{AudioBytes: 48000, SampleRate: 24000, Channels: 1},
	}
	markerAt := func(column int) {
		t.Helper()
		rows := m.translationAudioRows(m.translationLayout(), 8)
		wave := rows[1 : len(rows)-1]
		require.NotEmpty(t, wave)
		for _, row := range wave {
			require.Equal(t, '┃', []rune(row)[column])
			require.Equal(t, 1, strings.Count(row, "┃"))
		}
	}
	markerAt(0)
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	markerAt(36)
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	markerAt(71)
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	require.Equal(t, 500*time.Millisecond, m.seekPosition)
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	markerAt(58)
	m.replayDone = make(chan struct{})
	m.replayPosition.Store(int64(750 * time.Millisecond))
	markerAt(87)
	rows := m.translationAudioRows(m.translationLayout(), 8)
	require.Contains(t, rows[0], "00:00.750 / 00:01.000")
	studio := &audioWorkbench{}
	require.Equal(t, strings.TrimPrefix(studio.timelineRail(m.translationLayout().width, 87), "  "), rows[len(rows)-1])
}

func TestTranslationWaveformLeavesRoomForCaptionsAndWarnings(t *testing.T) {
	m := &terminalTranslationModel{
		width: 40, height: 16, started: true, finished: true,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}},
		state: terminalTranslationUpdate{
			Original: "Original words", Translation: "Translated words", Peaks: []float64{.25, .4, 0},
			Warning: "Playback stopped.",
		},
		result: terminalTranslationResult{AudioBytes: 48000, SampleRate: 24000, Channels: 1, Complete: true},
	}
	view := m.View().Content
	for _, text := range []string{"Original words", "Translated words", "00:00.000 / 00:01.000", "Playback stopped.", "? keys"} {
		require.Contains(t, view, text)
	}
	for _, row := range strings.Split(view, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(row), 40)
	}
	m.finished = false
	m.state.AudioBytes, m.state.SampleRate, m.state.Channels = 48000, 24000, 1
	require.Contains(t, strings.Join(m.translationAudioRows(m.translationLayout(), 6), "\n"), "00:01.000 received")
	m.state.SilenceOnly = true
	rows := strings.Join(m.translationAudioRows(m.translationLayout(), 6), "\n")
	require.Contains(t, rows, "No speech yet")
	require.NotContains(t, rows, "received")
	m.state = terminalTranslationUpdate{Translation: "Typed translation"}
	m.form.source = translationText
	require.Empty(t, m.translationAudioRows(m.translationLayout(), 8))
}

func TestTranslationAudioRailKeepsItsRowAcrossLiveUpdates(t *testing.T) {
	for _, width := range []int{36, 72, 115} {
		m := &terminalTranslationModel{started: true, color: true, dark: true, options: terminalTranslationOptions{Listen: true}}
		layout := translationLayout{width: width}
		for budget := 1; budget <= 12; budget++ {
			m.state = terminalTranslationUpdate{}
			empty := m.translationAudioRows(layout, budget)
			require.LessOrEqual(t, len(empty), budget)
			require.Contains(t, ansi.Strip(strings.Join(empty, "\n")), "Waiting for audio")
			m.state = terminalTranslationUpdate{Peaks: []float64{0, .5, 1}, AudioBytes: 48000, SampleRate: 24000, Channels: 1}
			live := m.translationAudioRows(layout, budget)
			require.Len(t, live, len(empty))
			for i, row := range live {
				require.LessOrEqual(t, ansi.StringWidth(row), width)
				if strings.Contains(ansi.Strip(empty[i]), "╶──") && strings.HasSuffix(ansi.Strip(empty[i]), "╴") {
					require.Equal(t, empty[i], row)
				}
			}
		}
		m.finished = true
		require.Empty(t, m.translationAudioRows(layout, 10))
	}
}

func TestTranslationReplayRetainsPlayerClockOnStop(t *testing.T) {
	m := &terminalTranslationModel{
		started: true, finished: true, result: terminalTranslationResult{AudioBytes: 48000, Channels: 1, SampleRate: 24000},
		cancelReplay: func() {}, replayDone: make(chan struct{}), replayErr: context.Canceled,
	}
	m.replayPosition.Store(int64(400 * time.Millisecond))
	close(m.replayDone)
	m.Update(terminalTranslationTick{})
	require.Equal(t, 400*time.Millisecond, m.seekPosition)

	m.replayDone, m.replayErr = make(chan struct{}), nil
	close(m.replayDone)
	m.Update(terminalTranslationTick{})
	require.Equal(t, time.Second, m.seekPosition)
}

func TestTranslationRetryKeepsSelectedStartAfterPlaybackFailure(t *testing.T) {
	for _, start := range []time.Duration{0, 500 * time.Millisecond} {
		m := &terminalTranslationModel{
			started: true, finished: true, seekPosition: start,
			result:       terminalTranslationResult{AudioBytes: 48000, Channels: 1, SampleRate: 24000},
			cancelReplay: func() {}, replayDone: make(chan struct{}), replayErr: audiomedia.ErrPlaybackFailed,
		}
		m.replayPosition.Store(int64(950 * time.Millisecond))
		close(m.replayDone)
		m.Update(terminalTranslationTick{})
		require.ErrorIs(t, m.lastErr, audiomedia.ErrPlaybackFailed)
		require.Equal(t, start, m.seekPosition)
	}
}

func TestTranslationPlayerControlsFollowReplayPosition(t *testing.T) {
	m := &terminalTranslationModel{
		width: 120, height: 34, started: true, finished: true,
		state:  terminalTranslationUpdate{HasLatency: true, Latency: 800 * time.Millisecond},
		result: terminalTranslationResult{Complete: true, AudioBytes: 48000, SampleRate: 24000, Channels: 1, stage: &terminalTranslationStage{}},
	}
	view := m.View().Content
	require.Contains(t, view, "Space play")
	require.NotContains(t, view, "First caption gap")
	m.replayDone = make(chan struct{})
	require.Contains(t, m.View().Content, "Space pause")
	require.Contains(t, m.View().Content, "Playing translation")
	m.replayDone = nil
	m.seekPosition = 400 * time.Millisecond
	require.Contains(t, m.View().Content, "Space resume")
	m.seekPosition = time.Second
	require.Contains(t, m.View().Content, "Space replay")
	m.showKeys = true
	require.Contains(t, m.View().Content, "First caption gap 800 ms")
}

func TestTranslationPauseAtPlayerTailOffersReplay(t *testing.T) {
	m := &terminalTranslationModel{
		width: 120, height: 36, started: true, finished: true,
		result:       terminalTranslationResult{stage: &terminalTranslationStage{}, AudioBytes: 195930, Channels: 1, SampleRate: 24000, SoundEnd: 4 * time.Second},
		cancelReplay: func() {}, replayDone: make(chan struct{}), replayErr: context.Canceled,
	}
	m.replayPosition.Store(int64(4030 * time.Millisecond))
	close(m.replayDone)
	m.Update(terminalTranslationTick{})
	require.Equal(t, m.result.duration(), m.seekPosition)
	require.Contains(t, m.View().Content, "Space replay")
	m.result.SoundEnd = m.result.duration()
	m.replayDone = make(chan struct{})
	close(m.replayDone)
	m.Update(terminalTranslationTick{})
	require.Equal(t, 4030*time.Millisecond, m.seekPosition, "keep audible final samples")
	m.seekPosition = m.result.duration()
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	require.Equal(t, m.result.duration()-500*time.Millisecond, m.seekPosition)
	require.Contains(t, m.View().Content, "Space resume")
}

func TestTranslationExplicitSeekCanReachSilentStart(t *testing.T) {
	m := &terminalTranslationModel{
		width: 120, height: 36, started: true, finished: true,
		result: terminalTranslationResult{AudioBytes: 195930, Channels: 1, SampleRate: 24000, ReplayStart: 2300 * time.Millisecond},
	}
	require.Equal(t, 2300*time.Millisecond, m.replayOffset())
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	require.Equal(t, 500*time.Millisecond, m.replayOffset())
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	require.Zero(t, m.replayOffset())
}
