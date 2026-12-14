package audio

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

func TestTerminalTranslationHistoryReadsSavedTracksAndKeepsDraft(t *testing.T) {
	m := &terminalTranslationModel{
		ctx: t.Context(), width: 40, height: 16, folder: t.TempDir(),
		form: terminalTranslationForm{source: translationText, text: "Another draft"},
	}
	result, _ := runTerminalText(t.Context(), func(context.Context, string, string, string) (translationTextResult, error) {
		return translationTextResult{Text: "Bonjour."}, nil
	}, "Hello.", "fr", "synthetic")
	require.NoError(t, result.Err)
	defer func() { require.NoError(t, result.Close()) }()
	saved, err := saveTerminalTranslation(t.Context(), result, m.folder)
	require.NoError(t, err)

	m.focusSetupAction()
	key := func(code rune) tea.Cmd {
		_, cmd := m.Update(tea.KeyPressMsg{Code: code})
		return cmd
	}
	key(tea.KeyDown)
	require.Contains(t, m.View().Content, "› Translation history")
	load := key(tea.KeyEnter)
	require.NotNil(t, load)
	m.Update(load())
	require.Contains(t, m.View().Content, "Translation History")
	require.Contains(t, m.View().Content, "1 saved")
	require.Contains(t, m.View().Content, "Complete")
	require.NotContains(t, m.View().Content, "↑↓ move")
	require.NotContains(t, m.View().Content, "Ctrl+L")
	m.color, m.dark = true, true
	list := m.View().Content
	require.Contains(t, list, m.translationLayout().accent.Render("› "))
	require.NotContains(t, list, "\x1b[48;")
	m.color = false
	key(tea.KeyEnter)
	view := m.View().Content
	require.Equal(t, "  Bonjour.", strings.Split(view, "\n")[2])
	require.Contains(t, view, "Tab switch track")
	require.NotContains(t, view, "↑↓ page")
	require.NotContains(t, view, "Page 1")
	require.NotContains(t, view, "P play")
	require.NotContains(t, view, "Ctrl+L")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 26})
	key('?')
	require.Contains(t, m.View().Content, "Ctrl+L full screen")
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	require.Contains(t, m.View().Content, "Ctrl+L compact")
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 16})
	require.NotContains(t, m.View().Content, "Ctrl+L")
	key(tea.KeyTab)
	require.Contains(t, m.View().Content, "Hello.")
	key(tea.KeyEsc)
	require.Contains(t, m.View().Content, "Translation History")
	key(tea.KeyEsc)
	require.Nil(t, m.history)
	require.Equal(t, "Another draft", m.form.text)
	contents, err := os.ReadFile(filepath.Join(saved, "translation.txt"))
	require.NoError(t, err)
	require.Equal(t, "Bonjour.", string(contents))
}

func TestTranslationHistoryAcceptsDisplayedPlaybackShortcut(t *testing.T) {
	folder := t.TempDir()
	translationHistoryFixture(t, folder, "translation-20261201-071510-42", true, []byte{1, 0}, nil)
	m := &terminalTranslationModel{ctx: t.Context(), width: 80, height: 24, folder: folder}
	m.focusSetupAction()
	t.Setenv("PATH", t.TempDir())
	_, load := m.Update(tea.KeyPressMsg{Code: 'h', Mod: tea.ModShift, Text: "H"})
	require.NotNil(t, load)
	m.Update(load())
	require.Contains(t, m.View().Content, "Enter open")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Contains(t, m.View().Content, "P play")
	require.NotContains(t, m.View().Content, "switch track")
	for _, key := range []tea.KeyPressMsg{{Code: 'p', Mod: tea.ModShift, Text: "P"}, {Code: 'p', Mod: tea.ModShift}} {
		_, play := m.Update(key)
		require.NotNil(t, play)
		m.workers.Wait()
		m.Update(terminalTranslationTick{})
		require.Contains(t, m.history.note, "FFplay")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
}

func TestTranslationSaveLocationAndReturnFromHistory(t *testing.T) {
	const hiddenParent = "session-d234b8220101d2952bf94d4b0b5ad505d2861a70e16588d20f34383452754b7c"
	folder := filepath.Join(t.TempDir(), hiddenParent, "translations")
	require.NoError(t, os.MkdirAll(folder, 0700))
	const id = "translation-20261201-071510-42"
	translationHistoryFixture(t, folder, id, true, []byte{1, 0}, nil)
	translationHistoryFixture(t, folder, "translation-20261202-091510-99", true, []byte{1, 0}, nil)
	for _, size := range [][2]int{{40, 16}, {120, 38}} {
		m := &terminalTranslationModel{ctx: t.Context(), width: size[0], height: size[1], folder: folder, started: true, finished: true}
		m.result.stage = &terminalTranslationStage{}
		m.result.AudioBytes = 2
		m.state.Original, m.state.Translation = "Hello", "Hola"
		if size[0] == 40 {
			require.Contains(t, m.View().Content, "Save to  Translation History")
		} else {
			require.Contains(t, m.View().Content, "S save to Translation History · Esc back")
		}
		require.Equal(t, 1, strings.Count(m.View().Content, "Translation History"))
		require.NotContains(t, m.View().Content, hiddenParent)
		m.saved, m.savedPath = true, filepath.Join(folder, id)
		result := m.View().Content
		require.Contains(t, result, "Saved  History · Dec 1, 07:15")
		require.NotContains(t, result, hiddenParent)
		require.NotContains(t, result, id)
		require.NotContains(t, result, "Save to")
		require.Contains(t, result, "H history")
		_, load := m.Update(tea.KeyPressMsg{Code: 'h'})
		m.Update(load())
		require.Contains(t, m.View().Content, "Folder  translations")
		require.NotContains(t, m.View().Content, hiddenParent)
		require.Equal(t, id, m.history.list.Items[m.history.choice].ID)
		require.Contains(t, m.View().Content, "↑↓ move · Enter open · ? keys")
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		require.Contains(t, m.View().Content, "Esc history")
		m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		require.Equal(t, result, m.View().Content)
	}
}

func TestTranslationSettingsRevealFullFolderOnlyWhenEditing(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "session-private", "Interviews")
	m := &terminalTranslationModel{ctx: t.Context(), width: 40, height: 16, folder: folder}
	m.form.settingsOpen = true
	require.Contains(t, m.View().Content, "Interviews")
	require.NotContains(t, m.View().Content, "session-private")
	m.openField("Save folder")
	require.Equal(t, folder, m.form.editor.Value())
}

func TestSavedTranslationPlaybackStaysVisibleWhileReadingLongCaptions(t *testing.T) {
	folder := t.TempDir()
	translationHistoryFixture(t, folder, "translation-20261201-071510-42", true, []byte{1, 0}, map[string]string{
		"translation.txt": strings.Repeat("Bonjour. ", 400), "original.txt": "Hello.",
	})
	m := &terminalTranslationModel{ctx: t.Context(), width: 40, height: 16, folder: folder}
	m.focusSetupAction()
	_, load := m.Update(tea.KeyPressMsg{Code: 'h'})
	m.Update(load())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Contains(t, m.View().Content, "P play · ↑↓ page · ? keys")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	require.Contains(t, m.View().Content, "Page 2")
	m.replayDone = make(chan struct{})
	require.Contains(t, m.View().Content, "P stop · ↑↓ page · ? keys")
	m.replayDone = nil
	m.Update(tea.KeyPressMsg{Code: '?'})
	require.Contains(t, m.View().Content, "Tab switch track")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	require.Contains(t, m.View().Content, "Hello.")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
}
