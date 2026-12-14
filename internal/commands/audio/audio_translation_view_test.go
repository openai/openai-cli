package audio

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/stretchr/testify/require"
)

func TestTerminalTranslationPanelFitsAcrossFrameThreshold(t *testing.T) {
	for _, width := range []int{40, 59, 60, 80, 81, 120} {
		for _, expanded := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/expanded=%t", width, expanded), func(t *testing.T) {
				m := &terminalTranslationModel{width: width, height: 16, expanded: expanded,
					options: terminalTranslationOptions{Config: audiolive.Config{Language: "fr"}}}
				m.focusSetupAction()
				check := func(content string) {
					t.Helper()
					require.NotContains(t, content, "\x1b")
					rows := strings.Split(content, "\n")
					require.LessOrEqual(t, len(rows), m.height)
					for _, row := range rows {
						require.Less(t, ansi.StringWidth(row), width)
					}
					if width >= 60 {
						require.True(t, strings.HasPrefix(rows[0], "╭"))
						require.Contains(t, content, "╯\n")
					}
				}
				setup := m.View().Content
				require.Contains(t, setup, "[Microphone]")
				require.Contains(t, setup, "French")
				require.Contains(t, setup, "› Start microphone")
				require.Contains(t, setup, "Enter start · ↑↓ move · ? keys")
				require.NotContains(t, setup, "Compact")
				require.NotContains(t, setup, "Expanded")
				check(setup)
				require.Regexp(t, `(?m)Live translation +To French *│?$`, setup)
				require.NotContains(t, setup, "L language")
				m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
				source := m.View().Content
				require.Contains(t, source, "› Input")
				require.Regexp(t, `\[Microphone\] Audio file  Typed text[^\n]*\n[^\n]*Start microphone`, source)
				body, footer, found := strings.Cut(source, "↔ input")
				require.True(t, found)
				require.NotContains(t, body, "·")
				require.Equal(t, " · ↑↓ move · ? keys", strings.TrimRight(footer, " "))
				m.Update(tea.KeyPressMsg{Code: '?'})
				more := m.View().Content
				require.Contains(t, more, "Ctrl+S settings")
				require.Equal(t, width >= 80, strings.Contains(more, "Ctrl+L"))
				check(more)
				m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

				m.started, m.finished = true, true
				m.result = terminalTranslationResult{stage: &terminalTranslationStage{}, Complete: true}
				m.state = terminalTranslationUpdate{Original: "How are you?", Translation: "Comment allez-vous ?"}
				result := m.View().Content
				require.Contains(t, result, "Completed")
				require.Contains(t, result, "How are you?")
				require.Contains(t, result, "Comment allez-vous ?")
				require.Contains(t, result, "T read · S save")
				check(result)
				for _, row := range strings.Split(result, "\n") {
					if strings.Contains(row, "Original") {
						require.Equal(t, expanded && width >= 80, strings.Contains(row, "Translation"))
					}
				}
			})
		}
	}
}

func TestTranslationSessionDotStaysAligned(t *testing.T) {
	for _, color := range []bool{false, true} {
		m := &terminalTranslationModel{width: 120, height: 34, started: true, dark: true, color: color}
		column := -1
		check := func(badge string) {
			t.Helper()
			row := strings.Split(ansi.Strip(m.View().Content), "\n")[1]
			before, _, found := strings.Cut(row, badge)
			require.True(t, found, row)
			if column < 0 {
				column = ansi.StringWidth(before)
			}
			require.Equal(t, column, ansi.StringWidth(before))
		}
		check("○ Connecting")
		m.state.State = "listening"
		check("● Listening")
		m.stopping = true
		check("● Stopped")
		m.finished = true
		check("● Stopped")
		m.result.Complete = true
		check("● Completed")
		if color {
			style := lipgloss.NewStyle().Foreground(lipgloss.Color("#8DC9A0"))
			require.Contains(t, m.View().Content, style.Render("● Completed"))
		}
	}
}

func TestTranslationFullScreenKeepsStopVisibleAcrossResize(t *testing.T) {
	m := &terminalTranslationModel{width: 180, height: 42, started: true,
		state: terminalTranslationUpdate{State: "listening", Original: "Hello", Translation: "Bonjour"}}
	toggle := tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl}
	compact := m.View().Content
	m.Update(tea.KeyPressMsg{Code: '?'})
	require.Contains(t, m.View().Content, "Ctrl+L full screen")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(toggle)
	for _, size := range [][2]int{{180, 42}, {64, 28}, {44, 26}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		rows := strings.Split(m.View().Content, "\n")
		require.Len(t, rows, size[1])
		require.Contains(t, rows[len(rows)-1], "? keys")
		require.Contains(t, rows[len(rows)-1], "Space stop")
		require.Contains(t, m.View().Content, "Bonjour")
		if size[0] >= 60 {
			require.Equal(t, size[0]-1, ansi.StringWidth(rows[0]))
			require.Contains(t, rows[len(rows)-2], "╰")
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 42})
	m.Update(toggle)
	require.Equal(t, compact, m.View().Content)
}

func TestNarrowTranslationKeepsWrappedCaptionAbovePlayer(t *testing.T) {
	m := &terminalTranslationModel{
		width: 40, height: 16, started: true, finished: true, languageGuess: "English",
		state: terminalTranslationUpdate{
			Original:    "Hello, how are you? It is a pleasure to meet you.",
			Translation: "你好，很高兴见到你。", HasLatency: true,
		},
		result: terminalTranslationResult{Complete: true, AudioBytes: 48000, SampleRate: 24000, Channels: 1, stage: &terminalTranslationStage{}},
	}
	view := m.View().Content
	for _, label := range []string{"Hello, how are you?", "meet you.", "Likely English", m.state.Translation, "00:01.000", "Space play"} {
		require.Contains(t, view, label)
	}
	require.LessOrEqual(t, strings.Count(view, "\n")+1, m.height)
}

func TestTerminalTranslationHighlightsSourceAcrossFocusAndLayoutChanges(t *testing.T) {
	m := &terminalTranslationModel{width: 122, height: 32, color: true, dark: true,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "fr"}}}
	m.focusSetupAction()
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	require.Equal(t, translationFile, m.form.source)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	row := m.form.row
	highlight := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#6C90F2")).Render("[Audio file]")
	compact := m.View().Content
	require.Contains(t, compact, highlight)
	require.Contains(t, ansi.Strip(compact), "Tab complete")

	toggle := tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl}
	m.Update(toggle)
	expanded := m.View().Content
	require.Contains(t, expanded, highlight)
	require.Contains(t, ansi.Strip(expanded), "Tab complete")
	require.Greater(t, ansi.StringWidth(strings.Split(expanded, "\n")[0]), ansi.StringWidth(strings.Split(compact, "\n")[0]))
	require.Equal(t, row, m.form.row)
	require.Equal(t, translationFile, m.form.source)
	require.False(t, m.started)

	m.Update(tea.WindowSizeMsg{Width: 40, Height: 16})
	require.Contains(t, m.View().Content, highlight)
	m.colorProfile = colorprofile.ANSI256
	highlight = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("69")).Render("[Audio file]")
	require.Contains(t, m.View().Content, highlight)
	m.color = false
	narrow := m.View().Content
	for _, source := range []string{"Microphone", "[Audio file]", "Typed text"} {
		require.Contains(t, narrow, source)
	}
	require.NotContains(t, narrow, "\x1b")
	m.Update(toggle)
	require.False(t, m.expanded)
}

func TestTerminalTranslationFileExampleStaysMuted(t *testing.T) {
	for _, dark := range []bool{true, false} {
		m := &terminalTranslationModel{width: 120, height: 34, color: true, dark: dark}
		m.focusSetupAction()
		m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
		_, muted, accent := m.styles()
		example := muted.Render(translationFileExample)
		require.Contains(t, m.View().Content, example)
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		require.Contains(t, m.View().Content, accent.Render("› ")+example)
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		view := m.View()
		require.Contains(t, view.Content, example)
		row := ansi.Strip(strings.Split(view.Content, "\n")[view.Cursor.Y])
		require.Contains(t, row, "Folder  .  › "+translationFileExample)
		require.True(t, strings.HasPrefix(ansi.TruncateLeft(row, view.Cursor.X, ""), translationFileExample))
		m.Update(tea.PasteMsg{Content: "actual.wav"})
		require.Contains(t, m.View().Content, "actual.wav")
		require.NotContains(t, m.View().Content, muted.Render("actual.wav"))
	}
}

func TestTerminalTranslationLanguagePickerFitsAndKeepsCurrentLanguage(t *testing.T) {
	m := &terminalTranslationModel{width: 120, height: 30, color: true, dark: true,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}}}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	m.focusSetupAction()
	key(tea.KeyUp)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	key(tea.KeyRight)
	key(tea.KeyDown)
	focused := lipgloss.NewStyle().Foreground(lipgloss.Color("#8AA8FF")).Render("› Portuguese")
	for _, width := range []int{120, 60, 59, 40} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 16})
		view := m.View().Content
		require.Contains(t, view, focused)
		rows := strings.Split(ansi.Strip(view), "\n")
		titleRow := 0
		if width >= 60 {
			titleRow = 1
		}
		require.Contains(t, rows[titleRow], "Translate to")
		require.Contains(t, rows[titleRow+3], "English ✓")
		require.Equal(t, 1, strings.Count(view, "✓"))
		require.Contains(t, rows[titleRow+2], "Chinese")
		require.Contains(t, rows[titleRow+2], "Japanese")
		require.Equal(t, "Arrows choose · Enter set · ? keys", strings.TrimSpace(rows[len(rows)-1]))
		require.Equal(t, translationLanguageColumnRows()+3+2*titleRow, len(rows))
		for _, row := range rows {
			require.LessOrEqual(t, ansi.StringWidth(row), 40)
		}
		for _, code := range translationLanguages {
			require.Contains(t, strings.Join(rows[titleRow+2:len(rows)-1], "\n"), audiolive.LanguageName(code))
		}
	}
	key(tea.KeyLeft)
	require.Contains(t, ansi.Strip(m.View().Content), "› French")
	key(tea.KeyEscape)
	require.Equal(t, "en", m.options.Config.Language)
	key(tea.KeyEnter)
	key(tea.KeyUp)
	key(tea.KeyUp)
	require.Contains(t, ansi.Strip(m.View().Content), "› Vietnamese")
	key(tea.KeyRight)
	key(tea.KeyEnter)
	require.Equal(t, "vi", m.options.Config.Language)
	require.False(t, m.started)
	key('l')
	require.Contains(t, ansi.Strip(m.View().Content), "› Vietnamese ✓")
}

func TestTerminalTranslationShowsAvailableSessionShortcuts(t *testing.T) {
	for _, tc := range []struct {
		name, state, shortcut string
		source                translationSource
		bytes                 int64
		stopping              bool
	}{
		{name: "connecting", state: "connecting", shortcut: "Esc cancel"},
		{name: "listening", state: "listening", shortcut: "Space stop · M mute"},
		{name: "playing file", state: "listening", source: translationFile, bytes: 2, shortcut: "Space stop"},
		{name: "typed text", source: translationText, shortcut: "Esc cancel"},
		{name: "natural completion", state: "stopping", bytes: 2, shortcut: "Space stop playback"},
		{name: "manual file stop", source: translationFile, stopping: true, state: "stopping", bytes: 2, shortcut: "Ctrl+C exit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &terminalTranslationModel{width: 40, height: 16, started: true, stopping: tc.stopping,
				state:   terminalTranslationUpdate{State: tc.state, AudioBytes: tc.bytes},
				form:    terminalTranslationForm{source: tc.source},
				options: terminalTranslationOptions{Listen: true, Config: audiolive.Config{Language: "en"}},
			}
			rows := strings.Split(m.View().Content, "\n")
			require.Equal(t, tc.shortcut+" · ? keys", strings.TrimSpace(rows[len(rows)-1]))
		})
	}
}

func TestTerminalTranslationEditorCaretFollowsFrameOnResize(t *testing.T) {
	m := &terminalTranslationModel{width: 59, height: 16, form: terminalTranslationForm{source: translationText}}
	m.focusSetupAction()
	require.Contains(t, m.View().Content, "Enter edit")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	empty := strings.Split(m.View().Content, "\n")
	require.Contains(t, empty[2], "Type or paste text")
	require.Contains(t, empty[3], "Enter apply")
	m.Update(tea.PasteMsg{Content: "世界"})
	for _, width := range []int{59, 60, 40, 100} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 16})
		view := m.View()
		require.NotNil(t, view.Cursor)
		require.Equal(t, tea.CursorBar, view.Cursor.Shape)
		require.True(t, view.Cursor.Blink)
		line := strings.Split(view.Content, "\n")[view.Cursor.Y]
		prefix := "  世界"
		if width >= 60 {
			prefix = "│ 世界"
		}
		require.True(t, strings.HasPrefix(line, prefix))
		require.Equal(t, ansi.StringWidth(prefix), view.Cursor.X)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	require.Equal(t, 12, m.form.editor.Height())
	expanded := m.View()
	rows := strings.Split(expanded.Content, "\n")
	require.Contains(t, rows[expanded.Cursor.Y], "世界")
	require.Len(t, rows, m.height)
	require.Contains(t, rows[m.height-2], "╰")
	require.Contains(t, rows[m.height-1], "F1 keys")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
	multiline := m.View()
	require.Equal(t, expanded.Cursor.Y+1, multiline.Cursor.Y)
	require.Contains(t, strings.Split(multiline.Content, "\n")[m.height-2], "╰")
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	require.Equal(t, 6, m.form.editor.Height())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "世界\n", m.form.text)
}

func TestTerminalTranslationHiddenEditorPreservesDraft(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 39, Height: 16}, {Width: 80, Height: 15}} {
		m := &terminalTranslationModel{ctx: t.Context(), width: 80, height: 24, form: terminalTranslationForm{source: translationText}}
		m.translateText = func(context.Context, string, string, string) (translationTextResult, error) {
			return translationTextResult{}, context.Canceled
		}
		t.Cleanup(m.workers.Wait)
		m.focusSetupAction()
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m.Update(tea.PasteMsg{Content: "Visible draft"})
		m.Update(size)
		require.Equal(t, "Resize to 40 × 16. Ctrl+C exits.", m.View().Content)
		for _, key := range []tea.KeyPressMsg{{Code: 'x', Text: "x"}, {Code: tea.KeyEnter}, {Code: 'g', Mod: tea.ModCtrl}} {
			_, cmd := m.Update(key)
			require.Nil(t, cmd)
			require.NotNil(t, m.form.editor)
			require.Equal(t, "Visible draft", m.form.editor.Value())
			require.False(t, m.started)
		}
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		require.Contains(t, m.View().Content, "Visible draft")
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		require.Equal(t, "Visible draft", m.form.text)
	}
}

func TestTerminalTranslationEditorShowsPastedTailImmediately(t *testing.T) {
	m := &terminalTranslationModel{width: 120, height: 32, form: terminalTranslationForm{source: translationText}}
	m.focusSetupAction()
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	draft := strings.Repeat("first line\n", 20) + "last line"
	key(tea.KeyEnter)
	m.Update(tea.PasteMsg{Content: draft})
	assertTail := func() {
		t.Helper()
		view := m.View()
		require.NotNil(t, view.Cursor)
		require.Contains(t, strings.Split(view.Content, "\n")[view.Cursor.Y], "last line")
	}
	assertTail()
	key(tea.KeyEnter)
	require.Equal(t, draft, m.form.text)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	assertTail()
}

func TestTerminalTranslationCaptionTracks(t *testing.T) {
	m := &terminalTranslationModel{finished: true, languageGuess: "English"}
	m.state.Original = "    Hello."
	m.state.Translation = " first\nsecond\nthird\nfourth\nfifth"
	rows := m.resultCaptions(translationLayout{width: 36}, 8, false)
	require.Equal(t, []string{
		"Original  Likely English", "  Hello.", "", "Translation", "  second", "  third", "  fourth", "  fifth",
	}, rows)
	require.Equal(t, "    Hello.", m.state.Original)
	require.Equal(t, " first\nsecond\nthird\nfourth\nfifth", m.state.Translation)

	m.state.Original = strings.Repeat("早", 20)
	rows = m.resultCaptions(translationLayout{width: 76}, 6, true)
	require.Len(t, rows, 6)
	require.Equal(t, "Original  Likely English"+strings.Repeat(" ", 16)+"Translation", rows[0])
	require.Contains(t, rows[1], "  "+strings.Repeat("早", 17))
	require.Contains(t, rows[2], "  "+strings.Repeat("早", 3))
	for i, caption := range []string{"first", "second", "third", "fourth", "fifth"} {
		row := rows[i+1]
		prefix, _, found := strings.Cut(row, caption)
		require.True(t, found, row)
		require.Equal(t, 42, ansi.StringWidth(prefix))
	}

	m.state.Original = strings.Repeat("-", 90)
	m.languageGuess = strings.Repeat("語", 30)
	require.Contains(t, m.resultCaptions(translationLayout{width: 76}, 6, true)[0], "…    Translation")
	for _, row := range m.resultCaptions(translationLayout{width: 76}, 6, true) {
		require.LessOrEqual(t, ansi.StringWidth(row), 76)
	}
}

func TestTerminalTranslationCaptionPlaceholdersAndTypedDraft(t *testing.T) {
	m := &terminalTranslationModel{}
	layout := translationLayout{width: 36}
	require.Equal(t, []string{
		"Original", "  Waiting for captions…", "", "Translation", "  Waiting for translation…",
	}, m.resultCaptions(layout, 6, false))

	m.form.source = translationText
	m.form.text = strings.Repeat("earlier\n", 1500) + "Latest sentence."
	rows := m.resultCaptions(layout, 6, false)
	require.Contains(t, rows, "  Latest sentence.")
	require.Equal(t, "Original", rows[0])
	require.Empty(t, m.state.Original)
	m.finished = true
	require.Equal(t, []string{
		"Original", "  No original captions", "", "Translation", "  No translated captions",
	}, m.resultCaptions(layout, 6, false))
}

func TestTranslationShortcutsKeepOneRowAndAcceptListedKeys(t *testing.T) {
	m := &terminalTranslationModel{width: 40, height: 16}
	m.focusSetupAction()
	// Legacy terminal input and enhanced keyboard protocols can encode the same character differently.
	for _, help := range []tea.KeyPressMsg{{Code: '?', Text: "?"}, {Code: '/', ShiftedCode: '?', Text: "?", Mod: tea.ModShift}} {
		m.Update(help)
		require.True(t, m.showKeys)
		expanded := m.View().Content
		require.Contains(t, expanded, "Ctrl+S settings")
		require.Contains(t, expanded, "P test sound")
		require.Contains(t, expanded, "Q exit")
		require.Equal(t, 1, strings.Count(expanded, "Esc"))
		require.Contains(t, expanded, "Esc close keys")
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		require.Nil(t, cmd)
		require.False(t, m.showKeys)
		footer := strings.Split(m.View().Content, "\n")
		require.Equal(t, "  Enter start · ↑↓ move · ? keys", footer[len(footer)-1])
	}
	m.Update(tea.KeyPressMsg{Code: '?'})
	_, exit := m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModShift, Text: "Q"})
	require.NotNil(t, exit)
	require.IsType(t, tea.QuitMsg{}, exit())
}

func TestTranslationEditorsPreserveQuestionMarks(t *testing.T) {
	for _, source := range []translationSource{translationFile, translationText} {
		m := &terminalTranslationModel{width: 40, height: 16, form: terminalTranslationForm{source: source}}
		m.focusSetupAction()
		if source == translationText {
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		question := tea.KeyPressMsg{Code: '/', ShiftedCode: '?', Text: "?", Mod: tea.ModShift}
		m.Update(question)
		require.False(t, m.showKeys)
		require.Equal(t, "?", m.form.editor.Value())
		require.Contains(t, m.View().Content, "F1 keys")
		m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
		require.True(t, m.showKeys)
		m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		require.Equal(t, "?", m.form.editor.Value())
		m.Update(question)
		require.Equal(t, "??", m.form.editor.Value())
	}
}

func TestTranslationExplainsMatchingSpeechWithoutHidingCaptions(t *testing.T) {
	for _, width := range []int{40, 80, 120} {
		for _, expanded := range []bool{false, true} {
			m := &terminalTranslationModel{
				ctx: t.Context(), width: width, height: 24, started: true, expanded: expanded,
				options: terminalTranslationOptions{Config: audiolive.Config{Language: "en"}},
				state:   terminalTranslationUpdate{State: "listening", Original: "Hello hello how are you today?"},
			}
			cmd := m.queueTranslationLanguageGuess()
			require.NotNil(t, cmd)
			m.Update(cmd())
			view := m.View().Content
			require.Contains(t, view, "Already in English.")
			require.NotContains(t, view, "Waiting for translation")
			m.microphone = &translationMicrophoneCapture{resume: make(chan struct{})}
			require.NotContains(t, m.View().Content, "Speak another language")
			m.microphone = nil
			for _, row := range strings.Split(view, "\n") {
				require.Less(t, ansi.StringWidth(row), width)
			}
			m.state.Translation = "Previous translated phrase."
			view = m.View().Content
			require.Contains(t, view, "Already in English")
			require.Contains(t, view, m.state.Translation)
			m.state.Translation = ""
			m.finished = true
			require.Contains(t, m.View().Content, "Already in English.")
			m.finished = false
			m.state.Original += " El tren sale a las nueve."
			cmd = m.queueTranslationLanguageGuess()
			require.NotNil(t, cmd)
			require.NotContains(t, m.View().Content, "Already in")
			m.Update(cmd())
			require.Contains(t, m.View().Content, "Waiting for translation")
			m.languageGuess = "Spanish + English"
			require.NotContains(t, m.View().Content, "Already in")
			m.languageGuess = "English"
			m.form.source = translationText
			require.NotContains(t, m.View().Content, "Already in")
		}
	}
}

func TestTranslationExplainsMissingLiveSpeech(t *testing.T) {
	m := &terminalTranslationModel{
		width: 120, height: 36, started: true, finished: true,
		options: terminalTranslationOptions{Config: audiolive.Config{Language: "es"}, Listen: true},
		state:   terminalTranslationUpdate{Translation: "Hola"},
		result:  terminalTranslationResult{stage: &terminalTranslationStage{}, Complete: true},
	}
	require.Contains(t, m.View().Content, "No audio received")
	m.result.AudioBytes, m.result.SampleRate, m.result.Channels = 48000, 24000, 1
	m.state.SilenceOnly = true
	require.Contains(t, m.View().Content, "Translation audio was silent")
	m.state.SilenceOnly = false
	m.result.FirstSoundAfterStop = true
	require.Contains(t, m.View().Content, "Speech arrived after Stop")
	m.result.FirstSoundAfterStop = false
	m.options.Listen = false
	require.Contains(t, m.View().Content, "Live playback was off")
	m.options.Listen = true
	require.NotContains(t, m.View().Content, "Live playback was off")
}
