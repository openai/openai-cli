package vectorstores

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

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

func TestStoreCopyBeforeNormalExit(t *testing.T) {
	for _, exit := range []rune{'q', tea.KeyEscape} {
		t.Run(tea.KeyPressMsg{Code: exit}.String(), func(t *testing.T) {
			m := modelForTest(t, modelService{})
			m.stores = []openai.VectorStore{{ID: "vs_other"}, {ID: "vs_selected"}}
			modelKey(m, tea.KeyDown)
			started, release := make(chan struct{}), make(chan struct{})
			var writes []string
			m.clipboard.write = func(ctx context.Context, id string) (bool, error) {
				close(started)
				select {
				case <-ctx.Done():
					return false, ctx.Err()
				case <-release:
					writes = append(writes, id)
					return true, nil
				}
			}
			copyCmd := modelKey(m, 'c')
			require.NotNil(t, copyCmd)
			done := make(chan tea.Msg, 1)
			go func() { done <- copyCmd() }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("copy never started")
			}
			require.Nil(t, modelKey(m, exit), "normal exit must wait for the pending write")
			require.False(t, m.quit)
			require.Nil(t, modelKey(m, 'c'))
			require.Nil(t, modelKey(m, tea.KeyEnter))
			close(release)
			select {
			case msg := <-done:
				require.Equal(t, []string{"vs_selected"}, writes)
				_, quit := m.Update(msg)
				require.True(t, m.quit)
				require.IsType(t, tea.QuitMsg{}, quit())
			case <-time.After(5 * time.Second):
				t.Fatal("copy never finished")
			}
		})
	}
}

type storeCopyOutput func(context.Context, []byte) (int, error)

func (f storeCopyOutput) WriteContext(ctx context.Context, data []byte) (int, error) {
	return f(ctx, data)
}

func TestStoreCopyTerminalAcknowledgement(t *testing.T) {
	t.Setenv("SSH_TTY", "/dev/synthetic")
	m := modelForTest(t, modelService{})
	m.stores = []openai.VectorStore{{ID: "vs_selected"}}
	var controls []string
	m.clipboard.write = storeClipboardWriter(storeCopyOutput(func(ctx context.Context, data []byte) (int, error) {
		controls = append(controls, string(data))
		return len(data), nil
	}))
	// Both keys can arrive before the command even starts.
	cmd := modelKey(m, 'c')
	require.Nil(t, modelKey(m, 'q'))
	quit := modelComplete(t, m, cmd)
	require.Equal(t, []string{ansi.SetSystemClipboard("vs_selected")}, controls)
	require.IsType(t, tea.QuitMsg{}, quit())
	require.NoError(t, m.lastErr)
	require.Contains(t, m.clipboard.notice, "requested")
}

func TestStoreCopyBlockedOutput(t *testing.T) {
	t.Setenv("SSH_TTY", "/dev/synthetic")
	for _, mode := range []string{"interrupt", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			m := newWorkspace(ctx, modelService{}, nil)
			t.Cleanup(func() { m.shutdown(cancel) })
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
			m.stores = []openai.VectorStore{{ID: "vs_selected"}}
			started := make(chan struct{})
			m.clipboard.write = storeClipboardWriter(storeCopyOutput(func(ctx context.Context, data []byte) (int, error) {
				close(started)
				<-ctx.Done()
				return 0, ctx.Err()
			}))
			cmd := modelKey(m, 'c')
			require.NotNil(t, cmd)
			done := make(chan tea.Msg, 1)
			go func() { done <- cmd() }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("terminal write never started")
			}
			require.Nil(t, modelKey(m, 'q'))
			if mode == "interrupt" {
				_, quit := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
				require.IsType(t, tea.QuitMsg{}, quit())
				require.Equal(t, 130, m.exitCode)
				m.shutdown(cancel)
				require.ErrorIs(t, (<-done).(workMessage).err, context.Canceled)
				return
			}
			select {
			case msg := <-done:
				require.ErrorIs(t, msg.(workMessage).err, context.DeadlineExceeded)
				_, quit := m.Update(msg)
				require.IsType(t, tea.QuitMsg{}, quit())
				require.ErrorContains(t, m.lastErr, "Could not copy the store ID.")
			case <-time.After(5 * time.Second):
				t.Fatal("normal exit did not bound the clipboard wait")
			}
		})
	}
}

func TestStoreCopyTerminalShortWrite(t *testing.T) {
	t.Setenv("SSH_TTY", "/dev/synthetic")
	write := storeClipboardWriter(storeCopyOutput(func(_ context.Context, data []byte) (int, error) {
		return len(data) - 1, nil
	}))
	confirmed, err := write(t.Context(), "vs_selected")
	require.False(t, confirmed)
	require.ErrorIs(t, err, io.ErrShortWrite)
}
