package vectorstores

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-go/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDuplicateStoreShortcutRequiresReviewAndExplicitConfirmation(t *testing.T) {
	var writes int
	m := managementModel(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /vector_stores/vs_source":
			serviceJSON(w, 200, `{"id":"vs_source","name":"Original","status":"completed","file_counts":{"completed":0,"total":0},"metadata":{}}`)
		case "GET /vector_stores/vs_source/files":
			serviceJSON(w, 200, `{"data":[],"has_more":false}`)
		case "POST /vector_stores":
			writes++
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"name":"copy","metadata":{}}`, string(body))
			serviceJSON(w, 200, `{"id":"vs_target","name":"copy","status":"completed","file_counts":{"completed":0,"total":0},"metadata":{}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			serviceJSON(w, 400, `{}`)
		}
	})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.stores = append(m.stores, openai.VectorStore{ID: "vs_source", Name: "Stale"})
	m.storesLoaded = true
	modelKey(m, tea.KeyDown)
	require.Contains(t, ansi.Strip(m.View().Content), "d duplicate")
	modelComplete(t, m, modelKey(m, 'd'))
	require.Equal(t, "duplicate", m.page)
	require.Equal(t, "Original", m.store.Name)
	require.Contains(t, ansi.Strip(m.View().Content), "storage costs")
	modelKey(m, tea.KeyEscape)
	require.Equal(t, "stores", m.page)
	require.Equal(t, 1, m.selected)
	modelComplete(t, m, modelKey(m, 'd'))
	modelKey(m, tea.KeyEnter)
	require.Equal(t, "duplicate", m.page)
	m.editor.SetValue("copy")
	modelKey(m, tea.KeyEnter)
	review := ansi.Strip(m.View().Content)
	require.Contains(t, review, "Reindex files? Costs may apply.")
	require.Contains(t, review, "y duplicate")
	require.Contains(t, review, "copy")
	require.Nil(t, modelKey(m, tea.KeyEnter))
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'y', IsRepeat: true})
	require.Nil(t, cmd)
	_, cmd = m.Update(tea.PasteMsg{Content: "y"})
	require.Nil(t, cmd)
	modelKey(m, tea.KeyEscape)
	require.Equal(t, "duplicate", m.page)
	require.Equal(t, "copy", m.editor.Value())
	modelKey(m, tea.KeyEnter)
	require.Zero(t, writes)
	cmd = modelKey(m, 'y')
	require.Nil(t, modelKey(m, 'y'))
	modelComplete(t, m, cmd)
	require.Equal(t, 1, writes)
	require.Equal(t, "home", m.page, m.note)
	require.Equal(t, "vs_target", m.store.ID)
	require.Equal(t, "vs_source", m.stores[2].ID)
	require.Contains(t, m.note, "Check Files")
}

func TestDuplicateStorePreservesPartialOutcome(t *testing.T) {
	for _, destination := range []*openai.VectorStore{nil, {ID: "vs_partial", Name: "Copy"}} {
		m := modelForTest(t, modelService{})
		m.store = &openai.VectorStore{ID: "vs_source", Name: "Source"}
		m.stores = []openai.VectorStore{*m.store}
		m.editor.SetValue("Copy")
		m.reviewDuplicate()
		m.busy, m.cancelling = true, true
		cause := errors.New("Check indexing")
		m.Update(workMessage{kind: "duplicate", store: destination, err: cause})
		require.ErrorIs(t, m.lastErr, cause)
		require.Nil(t, modelKey(m, 'y'), "another key must not replay the operation")
		require.False(t, m.busy)
		view := ansi.Strip(m.View().Content)
		require.Contains(t, view, cause.Error())
		if destination == nil {
			require.Contains(t, view, "Refresh the store list")
			require.Equal(t, "vs_source", m.store.ID)
			modelKey(m, tea.KeyEscape)
			require.Equal(t, "stores", m.page)
			continue
		}
		require.Contains(t, view, "Check Files")
		require.Contains(t, view, "vs_partial")
		require.Equal(t, "vs_partial", m.stores[0].ID)
		m.clipboard.write = func(_ context.Context, id string) (bool, error) { require.Equal(t, "vs_partial", id); return true, nil }
		modelComplete(t, m, modelKey(m, 'c'))
		modelKey(m, tea.KeyEscape)
		require.Equal(t, "manage", m.page)
		require.Equal(t, "vs_partial", m.store.ID)
	}
}
