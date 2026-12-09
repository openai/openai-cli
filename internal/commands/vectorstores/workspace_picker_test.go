package vectorstores

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestBrowserSelectAcrossFolders(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "Docs")
	require.NoError(t, os.Mkdir(sub, 0700))
	first, second := filepath.Join(root, "notes.txt"), filepath.Join(sub, "notes.txt")
	for _, path := range []string{first, second} {
		require.NoError(t, os.WriteFile(path, nil, 0600))
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 120, Height: 32}, {Width: 40, Height: 12}} {
		m := modelForTest(t, modelService{})
		m.Update(size)
		m.enter("browse")
		modelComplete(t, m, m.readDirectory(root))
		view := func() string { return ansi.Strip(m.View().Content) }
		modelKey(m, tea.KeySpace)
		require.Empty(t, m.selectedPaths, "folders cannot be marked")
		modelKey(m, tea.KeyDown)
		require.Contains(t, view(), "Space select")
		modelKey(m, tea.KeySpace)
		require.Contains(t, view(), "› [x] notes.txt")
		require.Contains(t, view(), "1 selected")
		require.Contains(t, view(), "Enter review selected")
		modelKey(m, tea.KeyUp)
		modelComplete(t, m, modelKey(m, tea.KeyEnter))
		require.Contains(t, view(), "› [ ] notes.txt")
		modelKey(m, tea.KeySpace)
		require.Equal(t, []string{first, second}, m.selectedPaths)
		for _, path := range m.selectedPaths {
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.True(t, os.SameFile(info, m.selectedInfo[path]))
		}
		require.Contains(t, view(), "2 selected")
		modelKey(m, tea.KeyTab)
		modelKey(m, tea.KeySpace)
		require.Len(t, m.selectedPaths, 2, "Space on an action must not toggle a file")
		modelComplete(t, m, modelKey(m, tea.KeyEnter))
		modelKey(m, tea.KeyUp) // From Parent folder back to the last row.
		modelKey(m, tea.KeySpace)
		require.Equal(t, []string{second}, m.selectedPaths)
		require.NotContains(t, m.selectedInfo, first)
		modelKey(m, tea.KeyTab)
		modelKey(m, tea.KeyTab)
		modelKey(m, tea.KeyTab)
		require.Contains(t, view(), "› Review selected")
		modelKey(m, tea.KeyEnter)
		require.Equal(t, "upload-review", m.page)
		require.False(t, m.busy)
	}
}

func TestBrowserSelectWhileFiltering(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "one note.txt")
	require.NoError(t, os.WriteFile(path, nil, 0600))
	m := modelForTest(t, modelService{})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.enter("browse")
	modelComplete(t, m, m.readDirectory(root))
	modelKey(m, tea.KeySpace)
	modelKey(m, '/')
	m.Update(tea.PasteMsg{Content: "one"})
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	require.Equal(t, "one ", m.browserFilter)
	require.Equal(t, []string{path}, m.selectedPaths)
	require.NotContains(t, ansi.Strip(m.View().Content), "Space select")
	m.Update(tea.PasteMsg{Content: "missing"})
	require.Empty(t, m.entries)
	require.Contains(t, ansi.Strip(m.View().Content), "1 selected")
	modelKey(m, tea.KeyTab)
	modelKey(m, tea.KeyTab)
	modelKey(m, tea.KeyTab)
	require.Contains(t, ansi.Strip(m.View().Content), "› Review selected")
	m.note = "Could not read this folder.\nChoose another folder or go back."
	require.Contains(t, ansi.Strip(m.View().Content), "› Review selected")
	modelKey(m, tea.KeyEsc)
	require.NoError(t, os.Remove(path))
	modelKey(m, tea.KeySpace)
	require.Empty(t, m.selectedPaths, "users can remove a selection after the file disappears")
	require.Empty(t, m.selectedInfo)
	modelKey(m, tea.KeySpace)
	require.Empty(t, m.selectedPaths)
	require.NotEmpty(t, m.note)
	require.NoError(t, os.Mkdir(path, 0700))
	modelKey(m, tea.KeySpace)
	require.Empty(t, m.selectedPaths, "the list entry now points to a directory")
}

func TestBrowserSelectAcrossBatchBoundary(t *testing.T) {
	root := t.TempDir()
	paths := make([]string, 2001)
	for i := range paths {
		paths[i] = filepath.Join(root, fmt.Sprintf("file-%04d.txt", i))
		require.NoError(t, os.WriteFile(paths[i], nil, 0600))
	}
	m := modelForTest(t, modelService{})
	m.enter("browse")
	modelComplete(t, m, m.readDirectory(root))
	for i := range paths {
		if i > 0 {
			modelKey(m, tea.KeyDown)
		}
		modelKey(m, tea.KeySpace)
	}
	require.Empty(t, m.note)
	require.Equal(t, paths, m.selectedPaths)
	require.Len(t, m.selectedInfo, len(paths))
	require.Contains(t, ansi.Strip(m.View().Content), "2001 selected")
	modelKey(m, tea.KeyEnter)
	require.Equal(t, "upload-review", m.page)
	require.Equal(t, paths, m.selectedPaths)
	require.False(t, m.busy)
}
