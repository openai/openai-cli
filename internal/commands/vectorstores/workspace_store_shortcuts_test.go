package vectorstores

import (
	"context"
	"errors"
	"net/http"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-go/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreShortcutCopiesFilteredSelection(t *testing.T) {
	for _, width := range []int{40, 120} {
		m := modelForTest(t, modelService{})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 12})
		m.store = &openai.VectorStore{ID: "vs_previous"}
		const target = "vs_full_long_ID_0123456789abcdef0123456789abcdef"
		m.stores = []openai.VectorStore{{ID: "vs_other"}, {ID: "vs_first", Name: "Audio"}, {ID: target, Name: "Audio"}}
		m.storesLoaded = true
		m.storeFilter = "audio"
		m.enter("stores")
		modelKey(m, tea.KeyDown)
		view := ansi.Strip(m.View().Content)
		require.Contains(t, view, "c copy ID")
		require.Contains(t, view, "r rename")
		var copied []string
		m.clipboard.write = func(_ context.Context, id string) (bool, error) {
			copied = append(copied, id)
			return true, nil
		}
		cmd := modelKey(m, 'c')
		require.Nil(t, modelKey(m, 'c'), "do not duplicate pending copies")
		modelComplete(t, m, cmd)
		require.Equal(t, []string{target}, copied)
		require.Contains(t, ansi.Strip(m.View().Content), "Store ID copied.")
		require.Equal(t, 1, m.selected)
		require.False(t, m.busy)
		modelKey(m, tea.KeyUp)
		require.NotContains(t, m.View().Content, "copied")
		cmd = modelKey(m, 'c')
		modelKey(m, tea.KeyDown)
		modelComplete(t, m, cmd)
		require.Empty(t, m.clipboard.notice, "a late confirmation must not apply to another row")
		require.Equal(t, []string{target, "vs_first"}, copied)
	}
}

func TestStoreShortcutCopyDetailsAndFailure(t *testing.T) {
	m := modelForTest(t, modelService{})
	m.store = &openai.VectorStore{ID: "vs_details"}
	m.enter("manage")
	var copyErr error
	m.clipboard.write = func(_ context.Context, id string) (bool, error) {
		require.Equal(t, "vs_details", id)
		return false, copyErr
	}
	require.Contains(t, m.View().Content, "c copy ID")
	modelComplete(t, m, modelKey(m, 'c'))
	require.Contains(t, m.View().Content, "Store ID copy requested.")
	modelKey(m, tea.KeyEnter)
	require.Equal(t, "document", m.page)
	require.Contains(t, m.View().Content, "c copy ID")
	copyErr = errors.New("sensitive synthetic detail")
	modelComplete(t, m, modelKey(m, 'c'))
	require.Contains(t, m.View().Content, "Copy failed")
	require.NotContains(t, m.View().Content, copyErr.Error())
	m.openDocument("File content", "text", "file")
	require.Nil(t, modelKey(m, 'c'))
}

func TestStoreShortcutsRejectUnsafeOrUnfocusedRows(t *testing.T) {
	m := modelForTest(t, modelService{})
	m.store = &openai.VectorStore{ID: "vs_stale"}
	m.clipboard.write = func(context.Context, string) (bool, error) { t.Fatal("unexpected clipboard write"); return false, nil }
	require.Nil(t, modelKey(m, 'c'))
	require.Nil(t, modelKey(m, 'r'))
	require.Nil(t, modelKey(m, 'd'))
	for _, id := range []string{"", "vs_bad\nvalue", "vs_unsafe\x1b", "vs_bad;cmd", "-wrong"} {
		m.stores = []openai.VectorStore{{ID: id}}
		require.Nil(t, modelKey(m, 'c'))
		require.Contains(t, m.clipboard.notice, "Cannot copy")
		require.Nil(t, modelKey(m, 'r'))
		require.Nil(t, modelKey(m, 'd'))
	}
	m.stores = []openai.VectorStore{{ID: "vs_valid"}}
	for _, key := range "crdy" {
		_, cmd := m.Update(tea.KeyPressMsg{Code: key, IsRepeat: true})
		require.Nil(t, cmd)
		_, cmd = m.Update(tea.KeyPressMsg{Code: key, Text: string(key), Mod: tea.ModAlt})
		require.Nil(t, cmd, "modified keys with printable text must not invoke a shortcut")
	}
	modelKey(m, tea.KeyTab)
	require.Nil(t, modelKey(m, 'c'))
	require.Nil(t, modelKey(m, 'r'))
	require.Nil(t, modelKey(m, 'd'))
	for _, page := range []string{"filter", "rename", "create", "home", "upload", "duplicate"} {
		m.enter(page)
		m.editor.SetValue("")
		for _, key := range "crdy" {
			m.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
		}
		require.Equal(t, "crdy", m.editor.Value(), page)
		require.False(t, m.busy)
		require.False(t, m.clipboard.pending)
	}
}

func TestStoreShortcutCtrlCStillExits(t *testing.T) {
	m := modelForTest(t, modelService{})
	m.stores = []openai.VectorStore{{ID: "vs_valid"}}
	m.clipboard.write = func(context.Context, string) (bool, error) { t.Fatal("Ctrl+C must not copy"); return false, nil }
	m.Update(tea.KeyPressMsg{Code: 'c', Text: "c", Mod: tea.ModCtrl})
	require.True(t, m.quit)
	require.Equal(t, 130, m.exitCode)
	require.False(t, m.clipboard.pending)
}

func TestStoreRenameShortcutRefreshesAndConfirms(t *testing.T) {
	var methods []string
	m := managementModel(t, func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		assert.Equal(t, "/vector_stores/vs_second", r.URL.Path)
		if r.Method == http.MethodGet {
			serviceJSON(w, 200, `{"id":"vs_second","name":"Fresh name"}`)
		} else {
			serviceJSON(w, 200, `{"id":"vs_second","name":"New name"}`)
		}
	})
	m.storesLoaded = true
	m.stores = append(m.stores, openai.VectorStore{ID: "vs_second", Name: "Old name"})
	modelKey(m, tea.KeyDown)
	modelComplete(t, m, modelKey(m, 'r'))
	require.Equal(t, "rename", m.page)
	require.Equal(t, "Fresh name", m.editor.Value())
	modelKey(m, tea.KeyEscape)
	require.Equal(t, "stores", m.page)
	require.Equal(t, 1, m.selected)
	modelComplete(t, m, modelKey(m, 'r'))
	m.editor.SetValue("New name")
	modelKey(m, tea.KeyEnter)
	require.Equal(t, []string{"GET", "GET"}, methods)
	modelComplete(t, m, modelKey(m, tea.KeyEnter))
	require.Equal(t, []string{"GET", "GET", "POST"}, methods)
	require.Equal(t, "stores", m.page)
	require.Equal(t, 1, m.selected)
	require.Equal(t, "New name", m.stores[1].Name)
	require.Equal(t, "demo", m.stores[0].Name)
}

func TestStoreRenameShortcutRespectsExpiredStore(t *testing.T) {
	m := modelForTest(t, modelService{getStore: func(_ context.Context, id string) (*openai.VectorStore, error) {
		return &openai.VectorStore{ID: id, Status: "expired"}, nil
	}})
	m.storesLoaded = true
	m.stores = []openai.VectorStore{{ID: "vs_expired"}}
	modelComplete(t, m, modelKey(m, 'r'))
	require.Equal(t, "stores", m.page)
	require.Contains(t, m.note, "read-only")
}
