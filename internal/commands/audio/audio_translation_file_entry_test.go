package audio

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestTranslationFileEntryFromInputTabs(t *testing.T) {
	m := &terminalTranslationModel{ctx: t.Context(), width: 40, height: 16}
	m.focusSetupAction()
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	require.Equal(t, "l", m.form.editor.Value())
	require.False(t, m.form.languagesOpen)
	m.Update(tea.KeyPressMsg{Code: tea.KeyExtended, Text: "ctrl+c"})
	m.Update(tea.PasteMsg{Content: "bad\nfile.wav"})
	require.Equal(t, "lctrl+c", m.form.editor.Value())
	require.Contains(t, m.View().Content, "single line")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Empty(t, m.form.path)

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	require.NoError(t, os.Mkdir(filepath.Join(dir, "My clips"), 0700))
	for _, name := range []string{"a 音.wav", "b.wav", "notes.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "My clips", name), []byte("test"), 0600))
	}
	m.form.row = slices.Index(m.fields(), "Source")
	m.Update(tea.PasteMsg{Content: "~/My"})
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	_, cmd := m.Update(tab)
	m.Update(cmd())
	require.True(t, strings.HasSuffix(m.form.editor.Value(), "My clips"+string(filepath.Separator)))
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(cmd())
	require.Contains(t, m.form.editor.Value(), "a 音.wav")
	require.Contains(t, m.View().Content, "› a 音.wav")
	require.Contains(t, m.View().Content, "b.wav")
	require.NotContains(t, m.View().Content, "of 2")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	require.Contains(t, m.form.editor.Value(), "b.wav")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Regexp(t, `^~[/\\]My clips[/\\]a 音.wav$`, m.form.path)
	require.True(t, m.form.pathEntered)
	require.Equal(t, "Start", m.fields()[m.form.row])
	require.False(t, m.started)
	m.form.row = slices.Index(m.fields(), "Source")
	m.Update(tea.PasteMsg{Content: "another.wav"})
	require.Equal(t, "another.wav", m.form.editor.Value())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Contains(t, m.form.path, "a 音.wav")
}

func TestTranslationFileEntryCancelsLateCompletions(t *testing.T) {
	m := &terminalTranslationModel{ctx: t.Context(), width: 80, height: 26,
		form: terminalTranslationForm{source: translationFile}}
	m.focusSetupAction()
	m.Update(tea.PasteMsg{Content: "track"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	result := cmd().(translationPathMatches)
	result.matches = []string{"track.wav"}
	m.Update(tea.WindowSizeMsg{Width: 39, Height: 15})
	m.Update(tea.PasteMsg{Content: "hidden"})
	m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	require.False(t, m.started)
	require.Equal(t, "track", m.form.editor.Value())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Error(t, result.lookup.Err())
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 26})
	m.Update(tea.PasteMsg{Content: "track"})
	m.Update(result)
	require.Equal(t, "track", m.form.editor.Value())
}

func TestTranslationFileEntryScrollsToWideCharacters(t *testing.T) {
	m := &terminalTranslationModel{width: 40, height: 16, form: terminalTranslationForm{source: translationFile}}
	m.focusSetupAction()
	m.Update(tea.PasteMsg{Content: strings.Repeat("字幕", 45) + "界Z"})
	for _, want := range []string{"Z", "界"} {
		m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		view := m.View()
		row := ansi.Strip(strings.Split(view.Content, "\n")[view.Cursor.Y])
		require.True(t, strings.HasPrefix(ansi.TruncateLeft(row, view.Cursor.X, ""), want), row)
	}
}

func TestTranslationFileEntryKeepsLiteralFlagPath(t *testing.T) {
	literal := "~/first\nsecond.wav"
	m := &terminalTranslationModel{width: 80, height: 26, form: terminalTranslationForm{source: translationFile, path: literal}}
	m.openField("File")
	require.Equal(t, `~/first\nsecond.wav`, m.form.editor.Value())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, literal, m.form.path)
	require.False(t, m.form.pathEntered)
}

func TestTranslationFileEntryArrowsFollowSetupRows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	m := &terminalTranslationModel{ctx: t.Context(), width: 120, height: 34,
		form: terminalTranslationForm{source: translationFile, workingDir: home}}
	m.focusSetupAction()
	key := func(code rune) tea.Cmd {
		_, cmd := m.Update(tea.KeyPressMsg{Code: code})
		return cmd
	}
	field := func() string { return m.fields()[m.form.row] }
	key(tea.KeyEnter)
	require.Contains(t, m.View().Content, "Folder  Home  › ")
	key(tea.KeyF1)
	require.Contains(t, m.View().Content, "↑↓ move")
	key(tea.KeyUp)
	require.Equal(t, "Source", field())
	require.Nil(t, m.form.editor)
	key(tea.KeyUp)
	require.Equal(t, "Language", field())
	key(tea.KeyDown)
	key(tea.KeyEnter)
	key(tea.KeyDown)
	require.Equal(t, "History", field())

	key(tea.KeyUp)
	m.Update(tea.PasteMsg{Content: "take.wav"})
	cmd := key(tea.KeyTab)
	key(tea.KeyDown)
	require.Equal(t, "Start", field())
	require.Equal(t, "take.wav", m.form.path)
	late := cmd().(translationPathMatches)
	require.Error(t, late.lookup.Err())
	m.Update(late)
	require.Nil(t, m.form.editor)
	require.False(t, m.started)

	key(tea.KeyUp)
	key(tea.KeyEnter)
	m.form.editor.SetValue("Clips/")
	key(tea.KeyDown)
	require.Equal(t, "History", field())
	require.NotContains(t, m.fields(), "Start")
	key(tea.KeyUp)
	key(tea.KeyEnter)
	require.Equal(t, "Clips/", m.form.editor.Value())
}

func TestTranslationFileBrowserShowsFolderAndNamedChoices(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, "Studio")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "Clips", "Live"), 0700))
	require.NoError(t, os.Mkdir(filepath.Join(root, "Cloud"), 0700))
	t.Chdir(root)
	m := &terminalTranslationModel{ctx: t.Context(), width: 40, height: 16,
		form: terminalTranslationForm{source: translationFile, workingDir: root}}
	m.focusSetupAction()
	view := func() string { return filepath.ToSlash(ansi.Strip(m.View().Content)) }
	press := func(code rune) {
		_, cmd := m.Update(tea.KeyPressMsg{Code: code})
		if cmd != nil {
			m.Update(cmd())
		}
	}
	require.Contains(t, view(), "Folder  …/Studio  › "+shortTranslationFileExample+"\n")
	require.NotContains(t, m.fields(), "Start")
	m.Update(tea.PasteMsg{Content: "Cl"})
	press(tea.KeyTab)
	require.Contains(t, view(), "Folder  …/Studio  › Clips/\n")
	require.Contains(t, view(), "› Clips/")
	require.Contains(t, view(), "Cloud/")
	press(tea.KeyDown)
	require.Contains(t, view(), "› Cloud/")
	press(tea.KeyUp)
	press(tea.KeyEnter)
	require.Contains(t, view(), "Folder  …/Clips  › Clips/Live/\n")
	require.Contains(t, view(), "› Live/")
	press(tea.KeyEnter)
	require.Contains(t, view(), "Folder  …/Live  › Clips/Live/\n")
	require.Contains(t, view(), "No matching files or folders.")
	press(tea.KeyEscape)
	require.Contains(t, view(), "Folder  …/Studio  › "+shortTranslationFileExample+"\n")
	require.Empty(t, m.form.path)
}
