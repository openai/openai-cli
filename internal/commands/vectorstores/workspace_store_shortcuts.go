package vectorstores

import (
	"context"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4"
)

type storeClipboard struct {
	write         func(context.Context, string) (bool, error)
	pending       bool
	quitAfterCopy bool
	notice        string
}

// Output serializes writes with the painter and acknowledges the complete
// control. Queuing it on the painter would let Stop discard a pending copy.
func storeClipboardWriter(output terminal.FrameOutput) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, id string) (bool, error) {
		var control string
		write := terminal.ClipboardWriter(func(s string) { control = s })
		confirmed, err := write(ctx, id)
		if err != nil || control == "" {
			return confirmed, err
		}
		n, err := output.WriteContext(ctx, []byte(control))
		if err == nil && n != len(control) {
			err = io.ErrShortWrite
		}
		return false, err
	}
}

// Never use a previously opened store while navigating the filtered picker.
func (m *workspace) storeShortcutTarget() *openai.VectorStore {
	switch {
	case m.page == "stores" && m.focus == 0:
		stores := m.filteredStores()
		if m.selected >= 0 && m.selected < len(stores) {
			return &stores[m.selected]
		}
	case m.page == "manage", m.page == "document" && m.documentBack == "manage":
		return m.store
	}
	return nil
}

func (m *workspace) documentFooter() string {
	if m.documentBack == "duplicate" {
		return "y duplicate · ↑↓ scroll · Esc edit"
	}
	if m.documentBack == "manage" {
		return "c copy ID · " + passageFooter
	}
	return passageFooter
}

func (m *workspace) copyStoreID(id string) tea.Cmd {
	if m.clipboard.pending || m.clipboard.write == nil {
		return nil
	}
	// A custom endpoint controls the ID. Keep pasted text safe to use as a shell argument.
	if !validStoreID(id) {
		m.clipboard.notice = "Cannot copy this store ID."
		return nil
	}
	m.clipboard.pending = true
	write, seq := m.clipboard.write, m.seq
	return m.workers.command(m.ctx, func(ctx context.Context) workMessage {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		confirmed, err := write(ctx, id)
		return workMessage{kind: "copy-id", id: seq, copiedID: id, confirmed: confirmed, err: err}
	})
}

func (m *workspace) finishStoreCopy(msg workMessage) {
	m.clipboard.pending = false
	store := m.storeShortcutTarget()
	if msg.id != m.seq || store == nil || store.ID != msg.copiedID {
		return
	}
	switch {
	case msg.err != nil:
		m.clipboard.notice = "Copy failed. Select the ID manually."
	case msg.confirmed:
		m.clipboard.notice = "Store ID copied."
	default:
		m.clipboard.notice = "Store ID copy requested."
	}
}

func (m *workspace) openSelectedStore(action string) tea.Cmd {
	store := m.storeShortcutTarget()
	if store == nil {
		return nil
	}
	id := store.ID
	if action != "" && !validStoreID(id) {
		m.note = "Cannot use this store. Check its ID."
		return nil
	}
	return m.start("store", "Opening store…", func(ctx context.Context) workMessage {
		store, err := m.service.GetStore(ctx, id)
		return workMessage{store: store, err: err, storeAction: action}
	})
}

func (m *workspace) returnToStoreList(note string) tea.Cmd {
	m.renameFromList = false
	cmd := m.enterWithNote("stores", note)
	m.selectCurrentStore()
	return cmd
}

func (m *workspace) selectCurrentStore() {
	if m.store == nil {
		return
	}
	for i, store := range m.filteredStores() {
		if store.ID == m.store.ID {
			m.selected = i
			break
		}
	}
}
