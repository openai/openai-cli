package vectorstores

import (
	"context"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-go/v4"
)

func (m *workspace) reviewDuplicate() tea.Cmd {
	name := strings.TrimSpace(m.editor.Value())
	if name == "" {
		m.note = "Enter a new store name."
		return nil
	}
	return m.openDetails("Reindex files? Costs may apply.", []detailField{
		{"New name", name},
		{"Source ID", m.store.ID},
		{"Files", strconv.FormatInt(m.store.FileCounts.Total, 10)},
		{"Storage", "The new store uses separate storage and may incur charges."},
	}, "duplicate")
}

func (m *workspace) duplicateStore() tea.Cmd {
	source, name := m.store, strings.TrimSpace(m.editor.Value())
	return m.start("duplicate", "Duplicating store…", func(ctx context.Context) workMessage {
		store, err := duplicateReviewedStore(ctx, m.service, source, name)
		return workMessage{store: store, err: err}
	})
}

// Creation and attachment are separate writes. Leave the confirmation screen
// even after cancellation so another key cannot replay an uncertain request.
func (m *workspace) finishDuplicate(msg workMessage) tea.Cmd {
	if msg.store == nil {
		if msg.err == nil {
			msg.err = workspaceFailure("The API returned no store ID.", nil)
		}
		m.lastErr = msg.err
		return m.openDetails("Check stores before retrying.", []detailField{
			{"Action", "Refresh the store list before creating another copy."},
			{"Details", m.errorMessage(msg.err)},
		}, "stores")
	}
	m.selectStore(msg.store)
	m.storeFilter = ""
	m.stores = append([]openai.VectorStore{*msg.store}, m.stores...)
	m.lastErr = msg.err
	if msg.err != nil {
		return m.openDetails("Store created. Check its files.", []detailField{
			{"Store ID", msg.store.ID},
			{"Action", "Check Files in this store before retrying."},
			{"Details", m.errorMessage(msg.err)},
		}, "manage")
	}
	return m.enterWithNote("home", "Store created. Check Files for indexing progress.")
}
