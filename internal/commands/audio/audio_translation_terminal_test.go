package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/audiomedia"
	"github.com/openai/openai-go/v4"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestTranslationSpeakerCheckUsesLocalPlayer(t *testing.T) {
	m := &terminalTranslationModel{ctx: t.Context(), width: 80, height: 24}
	m.options.Listen = true
	m.focusSetupAction()
	captured := make(chan []byte, 1)
	m.options.Play = func(ctx context.Context, source io.ReadCloser, rate, channels int, _ func(time.Duration)) error {
		defer source.Close()
		if rate != 24000 || channels != 1 {
			return audiomedia.ErrInvalidAudio
		}
		data, err := io.ReadAll(source)
		captured <- data
		return err
	}
	p := tea.KeyPressMsg{Code: 'p', Text: "p"}
	m.Update(tea.KeyPressMsg{Code: '?'})
	require.Contains(t, m.View().Content, "P test sound")
	_, cmd := m.Update(p)
	require.NotNil(t, cmd)
	_, duplicate := m.Update(p)
	require.Nil(t, duplicate)
	m.workers.Wait()
	data := <-captured
	require.Len(t, data, 24000)
	require.True(t, slices.ContainsFunc(data, func(b byte) bool { return b != 0 }))
	m.Update(terminalTranslationTick{})
	require.Contains(t, m.View().Content, "system sound output")
	require.False(t, m.started)

	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.form.row = slices.Index(m.fields(), "Playback")
	require.Contains(t, m.View().Content, "P test sound")
	m.options.Play = func(ctx context.Context, source io.ReadCloser, _, _ int, _ func(time.Duration)) error {
		defer source.Close()
		<-ctx.Done()
		return ctx.Err()
	}
	m.Update(p)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.workers.Wait()
	require.Nil(t, m.speakerCheck)
	require.True(t, m.options.Listen)
	require.False(t, m.started)
}

func TestTranslationResultPlaybackShortcuts(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	_, err = stage.files[0].Write([]byte{1, 0})
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	t.Setenv("PATH", t.TempDir())
	m := &terminalTranslationModel{
		ctx: t.Context(), width: 80, height: 24, started: true, done: make(chan struct{}), cancelRun: func() {},
		result: terminalTranslationResult{stage: stage, Complete: true, SpeechAfterStop: true, AudioBytes: 2, Channels: 1, SampleRate: 24000},
	}
	close(m.done)
	m.Update(terminalTranslationUpdateReady{session: m.done})
	require.Contains(t, m.View().Content, translationReplayPrompt)
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	require.NotContains(t, m.View().Content, translationReplayPrompt)
	m.note = translationReplayPrompt
	for _, key := range []tea.KeyPressMsg{
		{Code: tea.KeySpace, Text: " "}, {Code: tea.KeyEnter}, {Code: 'p', Text: "p"},
		{Code: 'p', Mod: tea.ModShift, Text: "P"}, {Code: 'p', Mod: tea.ModShift},
	} {
		_, cmd := m.Update(key)
		require.NotNil(t, cmd, key.String())
		require.Empty(t, m.note, "Clear the previous replay failure before retrying")
		m.workers.Wait()
		m.Update(terminalTranslationTick{})
		require.ErrorIs(t, m.lastErr, audiomedia.ErrPlayerUnavailable)
		require.Contains(t, m.View().Content, "Install FFmpeg with FFplay")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	require.Nil(t, cmd)
}

func TestTerminalTranslationWaitsForVisibleStartAndPreservesStopAtSmallSize(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	checks := 0
	m := &terminalTranslationModel{ctx: ctx, cancel: cancel, width: 30, height: 8, options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}}, validateCapture: func(string) error { checks++; return errors.New("capture unavailable") }}
	m.focusSetupAction()
	require.Nil(t, m.Init())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 0, checks)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 1, checks)
	require.False(t, m.started)
	require.Contains(t, m.View().Content, "capture unavailable")
	m.started = true
	m.stop = make(chan struct{})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	m.Update(tea.KeyPressMsg{Code: ' ', Text: " "})
	select {
	case <-m.stop:
	default:
		t.Fatal("small terminal prevented stopping capture")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	require.NotNil(t, cmd)
	require.Equal(t, 130, m.exitCode)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}
func TestTerminalTranslationRenderingSanitizesCaptionsAndFits(t *testing.T) {
	for _, size := range [][2]int{{40, 16}, {80, 24}, {120, 40}} {
		m := &terminalTranslationModel{width: size[0], height: size[1], color: true, dark: true, folder: "~/Downloads/gpt-audio", options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}}, state: terminalTranslationUpdate{Original: strings.Repeat("世界 hello ", 400), Translation: "caption\x1b[2J\u202e x\nline\ttab"}}
		content := m.View().Content
		require.NotContains(t, content, "\x1b[2J")
		require.NotContains(t, content, "\u202e")
		require.LessOrEqual(t, len(strings.Split(content, "\n")), size[1])
		for _, line := range strings.Split(content, "\n") {
			require.LessOrEqual(t, ansi.StringWidth(line), size[0])
		}
		require.Contains(t, content, "Start")
		require.NotContains(t, content, "Background")
	}
}
func TestTerminalTranslationCanRetryFromSetupWithDraft(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	m := &terminalTranslationModel{ctx: ctx, cancel: cancel, width: 45, height: 16,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "fr"}},
		form:    terminalTranslationForm{source: translationText, text: "A sample", textModel: "sample-model"}}
	m.translateText = func(_ context.Context, text, language, model string) (translationTextResult, error) {
		calls++
		if text != "A sample" || language != "French" || model != "sample-model" {
			t.Error("retry changed the draft, target language, or model")
		}
		if calls == 1 {
			return translationTextResult{}, audiolive.Failure("Access denied. Check model permissions.")
		}
		return translationTextResult{Text: "Exemple"}, nil
	}
	m.focusSetupAction()
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	_, wait := m.Update(enter)
	m.workers.Wait()
	require.NotNil(t, wait)
	oldUpdate := wait()
	m.Update(oldUpdate)
	require.False(t, m.started)
	require.Equal(t, 1, calls)
	require.Equal(t, "Start", m.fields()[m.form.row])
	view := m.View().Content
	require.Contains(t, view, "Retry translation")
	require.Contains(t, view, "Access denied")
	require.NotContains(t, view, "Interrupted")
	require.NotContains(t, view, "Save to")
	require.Error(t, m.lastErr)

	_, wait = m.Update(enter)
	m.workers.Wait()
	require.NotNil(t, wait)
	m.Update(oldUpdate)
	require.False(t, m.finished)
	m.Update(wait())
	require.Equal(t, 2, calls)
	require.NoError(t, m.lastErr)
	require.True(t, m.result.Complete)
	require.Contains(t, m.View().Content, "Exemple")
	require.NoError(t, m.result.Close())
}

func TestTerminalTranslationKeepsSetupCommandOutsidePanel(t *testing.T) {
	const action = "In your main terminal, run: '/synthetic long preview path/openai' help setup"
	policy := TranslationOptions{
		AuthenticationGuidance: func(*cli.Command, *openai.Error) AuthenticationGuidance {
			return AuthenticationGuidance{
				Summary:     "No API key is configured.",
				Action:      action,
				PanelAction: "Press Esc for setup instructions.",
			}
		},
	}
	failure := policy.explainAccess(nil, translationFailure(401, "", nil), false)
	m := &terminalTranslationModel{width: 40, height: 16, retrySetup: true, note: failure.Error(), lastErr: failure,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}}}
	m.focusSetupAction()

	view := m.View().Content
	require.Contains(t, view, "No API key is configured.")
	require.Contains(t, view, "Press Esc for setup instructions.")
	require.Contains(t, view, "? keys")
	require.NotContains(t, view, "preview path")

	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	require.True(t, m.form.settingsOpen)
	m.openField("Microphone")
	view = m.View().Content
	require.Contains(t, view, "No API key is configured.")
	require.NotContains(t, view, "preview path")
	require.NotContains(t, view, "Press Esc for setup instructions.")
	m.Update(tea.PasteMsg{Content: "first\nsecond"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Contains(t, strings.Join(strings.Fields(m.View().Content), " "), "Enter a single line for this setting.")

	_, back := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Nil(t, back)
	require.Nil(t, m.form.editor)
	_, back = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Nil(t, back)
	require.Equal(t, "Start", m.fields()[m.form.row])
	_, exit := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.NotNil(t, exit)
	require.IsType(t, tea.QuitMsg{}, exit())
	require.EqualError(t, m.lastErr, "No API key is configured.\n"+action)
}

func TestTerminalTranslationKeepsPartialCaptionsOnFailure(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	_, err = stage.files[2].WriteString("Received words")
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	m := &terminalTranslationModel{ctx: ctx, cancel: cancel, cancelRun: cancelRun, started: true, width: 80, height: 24, folder: t.TempDir(),
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}},
		latest:  terminalTranslationUpdate{Translation: "Received words"},
		result:  terminalTranslationResult{stage: stage, TranslationPath: filepath.Join(stage.directory, "translation.txt"), Err: audiolive.Failure("Connection lost.")},
		done:    make(chan struct{})}
	close(m.done)
	m.Update(m.waitForTranslationUpdate()())
	require.True(t, m.finished)
	require.True(t, m.hasResult())
	view := m.View().Content
	require.Contains(t, view, "Received words")
	require.Contains(t, view, "S save")
	require.NotContains(t, view, "Retry translation")
	require.ErrorIs(t, runCtx.Err(), context.Canceled)
	m.Update(tea.KeyPressMsg{Code: 's'})
	<-m.saveDone
	// The export finished just before the next UI tick.
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	code, finalErr := m.finishPanel()
	require.Equal(t, 130, code)
	require.EqualError(t, finalErr, "Connection lost.")
	require.Equal(t, "Connection lost.", m.note)
	require.True(t, m.saved)
	data, err := os.ReadFile(filepath.Join(m.savedPath, "translation.txt"))
	require.NoError(t, err)
	require.Equal(t, "Received words", string(data))
}

func TestTerminalTranslationExportIsCompletePrivateAndCollisionSafe(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	audio := []byte{1, 2, 3, 4}
	_, err = stage.files[0].Write(audio)
	require.NoError(t, err)
	_, err = stage.files[1].WriteString("Hola.\n")
	require.NoError(t, err)
	_, err = stage.files[2].WriteString("Hello.\n")
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	result := terminalTranslationResult{stage: stage, AudioPath: filepath.Join(stage.directory, "translation.pcm"), OriginalPath: filepath.Join(stage.directory, "original.txt"), TranslationPath: filepath.Join(stage.directory, "translation.txt"), AudioBytes: 4, SampleRate: 24000, Channels: 1, Complete: true}
	destination := t.TempDir()
	first, err := saveTerminalTranslation(t.Context(), result, destination)
	require.NoError(t, err)
	second, err := saveTerminalTranslation(t.Context(), result, destination)
	require.NoError(t, err)
	require.NotEqual(t, first, second)
	data, err := os.ReadFile(filepath.Join(first, "translation.wav"))
	require.NoError(t, err)
	require.Len(t, data, 48)
	require.Equal(t, "RIFF", string(data[:4]))
	require.Equal(t, audio, data[44:])
	captions, err := os.ReadFile(filepath.Join(first, "translation.txt"))
	require.NoError(t, err)
	require.Equal(t, "Hello.\n", string(captions))
	manifest, err := os.ReadFile(filepath.Join(first, "session.json"))
	require.NoError(t, err)
	require.Contains(t, string(manifest), `"complete":true`)
	require.FileExists(t, result.AudioPath)
}
func TestTerminalTranslationFailedExportRollsBackOnlyOwnedFiles(t *testing.T) {
	destination := t.TempDir()
	keep := filepath.Join(destination, "keep.txt")
	require.NoError(t, os.WriteFile(keep, []byte("keep"), 0600))
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	require.NoError(t, stage.finish())
	result := terminalTranslationResult{stage: stage, AudioBytes: 4, SampleRate: 24000, Channels: 1}
	_, err = saveTerminalTranslation(t.Context(), result, destination)
	require.Error(t, err)
	files, err := os.ReadDir(destination)
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "keep.txt", files[0].Name())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = saveTerminalTranslation(ctx, result, destination)
	require.ErrorIs(t, err, context.Canceled)
}

func TestTranslationBackWaitsForPlaybackBeforeClosingRecording(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	replay, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := &terminalTranslationModel{
		width: 96, height: 24, started: true, finished: true,
		options:      terminalTranslationOptions{Config: audiolive.Config{Language: "es"}, Device: "headset"},
		result:       terminalTranslationResult{stage: stage, AudioBytes: 48000, SampleRate: 24000, Channels: 1, Complete: true},
		cancelReplay: cancel, replayDone: make(chan struct{}),
	}
	require.Contains(t, m.View().Content, "Space pause · S save to Translation History · Esc back")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Nil(t, cmd)
	require.ErrorIs(t, replay.Err(), context.Canceled)
	require.DirExists(t, stage.directory)
	m.Update(tea.KeyPressMsg{Code: 's'})
	require.False(t, m.saving)
	close(m.replayDone)
	m.Update(terminalTranslationTick{})
	require.NoDirExists(t, stage.directory)
	require.False(t, m.started)
	require.Contains(t, m.View().Content, "Start microphone")
	require.Equal(t, "es", m.options.Config.Language)
	require.Equal(t, "headset", m.options.Device)
}

func TestTranslationSpaceStopsAndQueuesSaveUntilLastWord(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	m := &terminalTranslationModel{ctx: t.Context(), width: 96, height: 24, started: true, stop: make(chan struct{}),
		done: make(chan struct{}), cancelRun: func() {}, folder: t.TempDir(),
		state: terminalTranslationUpdate{State: "listening", AudioBytes: 48000, SampleRate: 24000, Channels: 1}}
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	select {
	case <-m.stop:
	default:
		t.Fatal("Space did not stop the microphone")
	}
	view := m.View().Content
	require.Contains(t, view, "● Stopped")
	require.Contains(t, view, "Esc back")
	require.NotContains(t, view, "Enter")
	require.NotContains(t, view, "00:01.000 received")
	m.Update(tea.KeyPressMsg{Code: 's'})
	require.True(t, m.savePending)
	require.False(t, m.saving)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.False(t, m.finished)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.False(t, m.backAfterStop)
	_, err = stage.files[2].WriteString("El tren llega a las once.")
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	m.latest = terminalTranslationUpdate{State: "complete", Translation: "El tren llega a las once."}
	m.result = terminalTranslationResult{stage: stage, Complete: true, TranslationPath: filepath.Join(stage.directory, "translation.txt")}
	close(m.done)
	m.Update(terminalTranslationUpdateReady{session: m.done})
	m.workers.Wait()
	m.Update(terminalTranslationTick{})
	require.True(t, m.saved)
	require.Equal(t, m.latest.Translation, string(terminalTranslationReadFile(t, filepath.Join(m.savedPath, "translation.txt"))))
}

func TestTranslationPartialResultDoesNotPromiseCompleteAudio(t *testing.T) {
	m := &terminalTranslationModel{
		width: 96, height: 24, started: true, stopping: true,
		done: make(chan struct{}), cancelRun: func() {},
		result: terminalTranslationResult{stage: &terminalTranslationStage{}, SpeechAfterStop: true, AudioBytes: 2, Channels: 1, SampleRate: 24000},
	}
	close(m.done)
	m.Update(terminalTranslationUpdateReady{session: m.done})
	view := m.View().Content
	require.Contains(t, view, "● Stopped")
	require.Contains(t, view, "Space play")
	require.NotContains(t, view, translationReplayPrompt)
}
