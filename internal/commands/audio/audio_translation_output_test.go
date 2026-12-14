package audio

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestTranslationDetectsOutputWithoutPlayback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	name, lookups := "External Headphones", 0
	m := &terminalTranslationModel{
		ctx: ctx, width: 80, height: 24, refreshOutput: make(chan struct{}, 1),
		lookupOutput: func(context.Context) string { lookups++; return name },
	}
	m.options.Listen = true
	m.focusSetupAction()
	cmd := m.Init()
	require.Zero(t, lookups)
	_, next := m.Update(cmd())
	require.Contains(t, m.View().Content, "Output: External Headphones")
	name = "Desktop speakers"
	m.requestOutputName()
	m.requestOutputName()
	_, next = m.Update(next())
	require.Equal(t, 2, lookups)
	require.Contains(t, m.View().Content, "Output: Desktop speakers")
	name = ""
	m.requestOutputName()
	_, next = m.Update(next())
	require.Contains(t, m.View().Content, "Output: System default")
	require.False(t, m.started)
	require.Nil(t, m.speakerCheck)
	cancel()
	require.Nil(t, next())
	require.Equal(t, 3, lookups)
}

func TestTranslationOutputFitsSetupAndAudioViews(t *testing.T) {
	m := &terminalTranslationModel{width: 40, height: 16, outputName: strings.Repeat("音", 40)}
	m.options.Listen = true
	m.focusSetupAction()
	view := m.View().Content
	require.Contains(t, view, "Output: ")
	require.Contains(t, view, "Start microphone")
	for line := range strings.SplitSeq(view, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(line), m.width)
	}
	m.options.Listen = false
	require.Contains(t, m.View().Content, "Sound off")
	m.form.source = translationText
	m.focusSetupAction()
	require.NotContains(t, m.View().Content, "Sound off")
	require.NotContains(t, m.View().Content, "Output: ")

	m.form.source, m.width, m.outputName = translationFile, 90, "USB headset"
	m.result.AudioBytes, m.result.SampleRate, m.result.Channels = 48000, 24000, 1
	m.finished = true // Replay still uses the default output with --no-playback.
	rows := m.translationAudioRows(m.translationLayout(), 3)
	require.Contains(t, rows[0], "USB headset")
	require.Contains(t, rows[0], audioSeekClock(time.Second))
}
