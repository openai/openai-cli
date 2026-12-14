package audio

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/stretchr/testify/require"
)

func TestTerminalTranslationEditsAndSavesTypedInput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := &terminalTranslationModel{ctx: ctx, cancel: cancel, width: 80, height: 24, folder: t.TempDir(),
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}},
		form:    terminalTranslationForm{textModel: "gpt-5-mini"}}
	draft := "@local.wav\n" + strings.Repeat("A line\n", 120) + "Hello"
	m.translateText = func(ctx context.Context, text, language, model string) (translationTextResult, error) {
		if text != draft || language != "French" || model != "example-model" {
			t.Errorf("unexpected typed translation settings")
		}
		input, output := int64(4), int64(0)
		return translationTextResult{Text: "Bonjour", InputTokens: &input, OutputTokens: &output}, nil
	}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	paste := func(value string) { m.Update(tea.PasteMsg{Content: value}) }
	m.focusSetupAction()
	key(tea.KeyRight)
	require.Contains(t, m.View().Content, "Audio file")
	key(tea.KeyRight)
	key(tea.KeyEnter)
	paste(strings.TrimSuffix(draft, "Hello"))
	key(tea.KeyEnter)
	key(tea.KeyUp)
	key(tea.KeyUp)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	key(tea.KeyDown)
	key(tea.KeyEnter)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	paste("Hello")
	key(tea.KeyF2)
	require.True(t, m.form.settingsOpen)
	key(tea.KeyUp)
	require.Contains(t, m.View().Content, "› Models  ▸")
	key(tea.KeyEnter)
	key(tea.KeyDown)
	key(tea.KeyDown)
	key(tea.KeyDown)
	require.Equal(t, "Text model", m.fields()[m.form.row])
	key(tea.KeyEnter)
	require.NotNil(t, m.form.editor)
	m.form.editor.SetValue("example-model")
	key(tea.KeyEnter)
	require.False(t, m.started)
	_, wait := m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	require.True(t, m.started)
	m.workers.Wait()
	require.NotNil(t, wait)
	m.Update(wait())
	require.True(t, m.result.Complete)
	require.Contains(t, m.View().Content, "Response time")
	require.Contains(t, m.View().Content, "Output 0 tokens")
	key('s')
	m.workers.Wait()
	m.Update(terminalTranslationTick{})
	require.True(t, m.saved)
	content, err := os.ReadFile(filepath.Join(m.savedPath, "translation.txt"))
	require.NoError(t, err)
	require.Equal(t, "Bonjour", string(content))
	content, err = os.ReadFile(filepath.Join(m.savedPath, "original.txt"))
	require.NoError(t, err)
	require.Equal(t, draft, string(content))
	require.NoFileExists(t, filepath.Join(m.savedPath, "translation.wav"))
	stage := m.result.Directory
	export := m.savedPath
	key('n')
	require.NoDirExists(t, stage)
	require.False(t, m.started)
	require.Equal(t, draft, m.form.text)
	key(tea.KeyEscape)
	code, err := m.finishPanel()
	require.NoError(t, err)
	require.Zero(t, code)
	require.Equal(t, export, m.savedPath)
}

func TestTerminalTranslationCancelsTypedInput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := &terminalTranslationModel{ctx: ctx, cancel: cancel, width: 80, height: 24,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}},
		form:    terminalTranslationForm{source: translationText, text: "Keep this draft"}}
	m.translateText = func(ctx context.Context, _, _, _ string) (translationTextResult, error) {
		<-ctx.Done()
		return translationTextResult{}, audiolive.Failure("The translator stopped.")
	}
	m.focusSetupAction()
	_, wait := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	select {
	case <-m.done:
	case <-time.After(3 * time.Second):
		t.Fatal("typed request did not cancel")
	}
	require.NotNil(t, wait)
	m.Update(wait())
	require.True(t, m.finished)
	require.NoError(t, m.lastErr)
	require.False(t, m.hasResult())
	require.Contains(t, m.View().Content, "Stopped")
	m.Update(tea.KeyPressMsg{Code: 'n'})
	require.Equal(t, "Keep this draft", m.form.text)
}

func TestTerminalTranslationSourceSelectionNeverStartsCapture(t *testing.T) {
	m := &terminalTranslationModel{width: 40, height: 16,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}}}
	m.focusSetupAction()
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	view := m.View().Content
	for _, expected := range []string{"[Microphone]", "Audio file", "Typed text", "To English", "› Start microphone"} {
		require.Contains(t, view, expected)
	}
	require.NotContains(t, view, "Transcription")
	require.NotContains(t, view, "\x1b")
	key(tea.KeyRight)
	key(tea.KeyLeft)
	key(tea.KeyEnter)
	require.False(t, m.started)
	require.Equal(t, "Start", m.fields()[m.form.row])
	key(tea.KeyUp)
	require.Contains(t, m.View().Content, "› Input")
	key(tea.KeyUp)
	require.Contains(t, m.View().Content, "› To English")
	key(tea.KeyDown)
	require.Contains(t, m.View().Content, "› Input")
	key(tea.KeyUp)
	key(tea.KeyEnter)
	require.Contains(t, m.View().Content, "› English")
	key(tea.KeyDown)
	key(tea.KeyEscape)
	require.Equal(t, "en", m.options.Config.Language)
	require.False(t, m.form.languagesOpen)
	key(tea.KeyEnter)
	key(tea.KeyDown)
	key(tea.KeyEnter)
	require.Equal(t, "fr", m.options.Config.Language)
	require.Equal(t, "Start", m.fields()[m.form.row])
	require.False(t, m.started)
}

func TestTerminalTranslationSharesSettingsAcrossSources(t *testing.T) {
	m := &terminalTranslationModel{width: 40, height: 16,
		form: terminalTranslationForm{path: "take.wav", text: "Keep this draft"}}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	m.focusSetupAction()
	for _, source := range []translationSource{translationMicrophone, translationFile, translationText} {
		require.Equal(t, source, m.form.source)
		before := m.View().Content
		require.NotContains(t, m.fields(), "Settings")
		require.NotContains(t, before, "Ctrl+S settings")
		key(tea.KeyF1)
		require.Contains(t, m.View().Content, "Ctrl+S settings")
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		require.True(t, m.form.settingsOpen)
		require.Equal(t, []string{"Save folder", "Microphone", "Playback", "Noise reduction", "Models"}, m.fields())
		require.NotContains(t, m.View().Content, "Transcription")
		key(tea.KeyUp)
		require.Contains(t, m.View().Content, "Enter expand")
		key(tea.KeyEnter)
		require.Contains(t, m.View().Content, "› Models  ▾")
		require.Contains(t, m.View().Content, "Enter collapse")
		require.Equal(t, []string{"Audio model", "Transcription", "Text model"}, m.fields()[5:])
		for range m.fields() {
			view := m.View().Content
			field := m.fields()[m.form.row]
			label := field
			if field == "Audio model" {
				label = "Translation"
			} else if field == "Text model" {
				label = "Typed text"
			}
			require.Contains(t, view, "› "+label)
			require.NotContains(t, view, "Ctrl+L")
			require.LessOrEqual(t, len(strings.Split(view, "\n")), m.height)
			for _, line := range strings.Split(view, "\n") {
				require.LessOrEqual(t, ansi.StringWidth(line), m.width)
			}
			if field == "Playback" {
				if source == translationMicrophone {
					key(tea.KeyEnter)
				}
				require.True(t, m.options.Listen)
			}
			switch field {
			case "Audio model", "Transcription", "Text model":
				if source == translationMicrophone {
					key(tea.KeyEnter)
					require.NotNil(t, m.form.editor)
					m.form.editor.SetValue("example-" + label)
					key(tea.KeyEnter)
				}
				require.Equal(t, "example-"+label, m.fieldValue(field))
			}
			key(tea.KeyDown)
		}
		key(tea.KeyEnter)
		require.Contains(t, m.View().Content, "› Models  ▸")
		require.NotContains(t, m.View().Content, "Transcription")
		key(tea.KeyRight)
		require.Contains(t, m.View().Content, "› Models  ▾")
		key(tea.KeyEscape)
		if source == translationMicrophone {
			require.Contains(t, before, "Sound off")
			require.Contains(t, m.View().Content, "System default")
			require.Equal(t, "Start", m.fields()[m.form.row])
		} else {
			require.Equal(t, before, m.View().Content)
		}
		require.Equal(t, "take.wav", m.form.path)
		require.Equal(t, "Keep this draft", m.form.text)
		require.False(t, m.started)
		key(tea.KeyRight)
	}
}

func TestTerminalTranslationReturnsToUnappliedEditorFromSettings(t *testing.T) {
	for _, tc := range []struct {
		source translationSource
		field  string
	}{
		{translationFile, "File"},
		{translationText, "Text"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			m := &terminalTranslationModel{width: 80, height: 24, form: terminalTranslationForm{source: tc.source}}
			*m.editableField(tc.field) = "draft"
			m.focusSetupAction()
			key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
			key(tea.KeyUp)
			key(tea.KeyEnter)
			key(tea.KeyLeft)
			m.Update(tea.KeyPressMsg{Code: ',', Text: ","})
			require.NotNil(t, m.form.editor)
			edited := m.form.editor.Value()
			column := m.form.editor.Column()
			require.Contains(t, edited, ",")
			require.NotContains(t, m.View().Content, "settings")
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			require.True(t, m.form.settingsOpen)
			key(tea.KeyEscape)
			require.False(t, m.form.settingsOpen)
			require.Equal(t, tc.field, m.fields()[m.form.row])
			require.NotNil(t, m.form.editor)
			require.Equal(t, edited, m.form.editor.Value())
			require.Equal(t, column, m.form.editor.Column())
			key(tea.KeyEscape)
			require.Nil(t, m.form.editor)
			require.Equal(t, "draft", *m.editableField(tc.field))
		})
	}
}

func TestTerminalTranslationShowsOneEditorActionForEmptyInput(t *testing.T) {
	for _, tc := range []struct {
		source                       translationSource
		field, label, prompt, action string
	}{
		{translationText, "Text", "Draft", "Write or paste text…", "Translate text"},
		{translationFile, "File", "File", "e.g. clip.wav", "Translate file"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			m := &terminalTranslationModel{width: 40, height: 16,
				options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}}}
			key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
			m.focusSetupAction()
			key(tea.KeyRight)
			if tc.source == translationText {
				key(tea.KeyRight)
			}
			empty := m.View().Content
			require.Contains(t, empty, tc.prompt)
			require.Contains(t, empty, "↔ input · ↑↓ move · ")
			require.NotContains(t, empty, "Ctrl+S settings")
			require.NotContains(t, empty, tc.action)
			require.NotContains(t, m.fields(), "Start")

			key(tea.KeyEnter)
			require.NotNil(t, m.form.editor)
			key(tea.KeyEscape)
			require.Contains(t, m.View().Content, "› "+tc.prompt)
			key(tea.KeyUp)
			require.Contains(t, m.View().Content, "› Input")
			key(tea.KeyUp)
			key(tea.KeyEnter)
			key(tea.KeyDown)
			key(tea.KeyEnter)
			require.Equal(t, "fr", m.options.Config.Language)
			m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
			require.NotNil(t, m.form.editor)
			m.form.editor.SetValue("例  sample")
			key(tea.KeyEnter)
			display := "例 sample"
			if tc.source == translationFile {
				display = "例  sample"
			}
			require.Contains(t, m.View().Content, tc.label+"  "+display)
			require.Contains(t, m.View().Content, "› "+tc.action)
			require.Equal(t, "例  sample", *m.editableField(tc.field))

			key(tea.KeyUp)
			key(tea.KeyEnter)
			m.form.editor.SetValue("  ")
			key(tea.KeyEnter)
			require.Contains(t, m.View().Content, "› "+tc.prompt)
			require.Contains(t, m.View().Content, tc.prompt)
			require.NotContains(t, m.fields(), "Start")
			require.False(t, m.started)
		})
	}
}

func TestTerminalTranslationSetupPreservesRecoveryOrder(t *testing.T) {
	m := &terminalTranslationModel{width: 40, height: 16, retrySetup: true,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}},
		note:    "The translation service could not connect. Check your API connection and try again."}
	m.focusSetupAction()
	view := m.View().Content
	require.Contains(t, view, "› Retry translation")
	require.Contains(t, view, "Enter retry")
	require.Contains(t, strings.Join(strings.Fields(view), " "), m.note)
	require.LessOrEqual(t, len(strings.Split(view, "\n")), m.height)
}

func TestTerminalTranslationLanguageShortcut(t *testing.T) {
	m := &terminalTranslationModel{width: 40, height: 16,
		form:    terminalTranslationForm{source: translationText, text: "Hello", settingsOpen: true},
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}}}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	for i := range m.fields() {
		m.form.row = i
		key('l')
		require.True(t, m.form.languagesOpen)
		require.Contains(t, m.View().Content, "› English")
		key(tea.KeyDown)
		key(tea.KeyEscape)
		require.False(t, m.form.languagesOpen)
		require.Equal(t, i, m.form.row)
		require.Equal(t, "en", m.options.Config.Language)
	}
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModShift, Text: "L"})
	key(tea.KeyDown)
	key(tea.KeyEnter)
	require.Equal(t, "fr", m.options.Config.Language)
	require.Equal(t, "Start", m.fields()[m.form.row])
	require.False(t, m.started)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	for _, letter := range "lL" {
		m.Update(tea.KeyPressMsg{Code: letter, Text: string(letter)})
	}
	require.Equal(t, "HellolL", m.form.editor.Value())
	require.False(t, m.form.languagesOpen)
}

func TestTerminalTranslationCompactResultsIncludeControls(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	tokens := int64(1234567)
	m := &terminalTranslationModel{width: 40, height: 16, started: true, finished: true,
		state:  terminalTranslationUpdate{Original: strings.Repeat("original ", 20), Translation: strings.Repeat("translated ", 20), HasLatency: true, Latency: time.Second, InputTokens: &tokens, OutputTokens: &tokens, Peaks: []float64{.5, 1}},
		result: terminalTranslationResult{stage: stage, AudioBytes: 1000, SampleRate: 100, Channels: 1, Complete: true},
		note:   "Synthetic warning"}
	view := m.View().Content
	require.LessOrEqual(t, len(strings.Split(view, "\n")), 16)
	for _, line := range strings.Split(view, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(line), 40)
	}
	for _, label := range []string{"Original", "Translation", "Space play", "S save", "Esc back"} {
		require.Contains(t, view, label)
	}
	for _, label := range []string{"T read", "←→ seek", "N new", "Ctrl+L", "First caption gap"} {
		require.NotContains(t, view, label)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	require.Equal(t, 500*time.Millisecond, m.seekPosition)
	m.Update(tea.KeyPressMsg{Code: '?'})
	expanded := m.View().Content
	require.LessOrEqual(t, len(strings.Split(expanded, "\n")), m.height)
	for _, label := range []string{"Original", "Translation", "T read", "←→ seek", "N new", "Esc close keys"} {
		require.Contains(t, expanded, label)
	}
	require.NotContains(t, expanded, "Ctrl+L")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 26})
	require.Contains(t, m.View().Content, "Ctrl+L full screen")
	_, back := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Nil(t, back)
	require.Contains(t, m.View().Content, "? keys")
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	require.Zero(t, m.seekPosition)
	_, back = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Nil(t, back)
	require.False(t, m.started)
	require.Contains(t, m.View().Content, "Start microphone")
	_, exit := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.NotNil(t, exit)
	require.IsType(t, tea.QuitMsg{}, exit())
}

func TestTerminalTranslationReadsEntireTranscriptInPages(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	original := "Original\x1b[2J\u202e text"
	translated := "Beginning " + strings.Repeat("世界 ab ", 700) + "end of transcript"
	_, err = stage.files[1].WriteString(original)
	require.NoError(t, err)
	_, err = stage.files[2].WriteString(translated)
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	m := &terminalTranslationModel{width: 40, height: 16, started: true, finished: true,
		result: terminalTranslationResult{stage: stage, Complete: true}, state: terminalTranslationUpdate{Translation: "display tail"}}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	key('t')
	require.Contains(t, m.View().Content, "Beginning ")
	var all strings.Builder
	for m.transcript != nil {
		visible := strings.Split(m.View().Content, "\n")
		require.GreaterOrEqual(t, len(visible), 2+len(m.transcript.rows))
		require.Contains(t, m.View().Content, "↑↓ page")
		for i, row := range m.transcript.rows {
			require.Equal(t, "  "+row, visible[2+i])
			all.WriteString(row)
		}
		if m.transcript.next == m.transcript.reader.Size() {
			break
		}
		before := m.transcript.next
		key(tea.KeyPgDown)
		require.Greater(t, m.transcript.next, before)
	}
	require.Equal(t, translated, all.String())
	require.True(t, strings.HasSuffix(strings.Join(m.transcript.rows, ""), "transcript"))
	key(tea.KeyPgUp)
	require.NotContains(t, strings.Join(m.transcript.rows, ""), "transcript")
	start := m.transcript.starts[len(m.transcript.starts)-1]
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	require.True(t, m.expanded)
	require.False(t, m.transcript.original)
	require.Equal(t, start, m.transcript.starts[len(m.transcript.starts)-1])
	key(tea.KeyTab)
	view := m.View().Content
	require.Contains(t, view, "Original")
	require.NotContains(t, view, "\x1b")
	require.NotContains(t, view, "\u202e")
	key(tea.KeyEscape)
	require.Nil(t, m.transcript)
	require.Contains(t, m.View().Content, "T read")
}
