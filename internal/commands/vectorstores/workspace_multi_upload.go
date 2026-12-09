package vectorstores

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The file_batches endpoint accepts at most 2,000 file IDs per request.
const maxUploadBatchFiles = 2000

type uploadSelection struct {
	selectedPaths []string
	selectedInfo  map[string]os.FileInfo
	// Successful uploads form a prefix. Keep their IDs if a later upload fails.
	uploadedIDs       []string
	paused, uncertain bool
}

func (m *workspace) canResumeUploads() bool {
	return m.paused && !m.uncertain && !errors.Is(m.lastErr, errChangedSelection)
}

func (m *workspace) createBatch(ids []string, opts AttachOptions) tea.Cmd {
	id := m.store.ID
	return m.start("batch-create", "Attaching selected files…", func(ctx context.Context) workMessage {
		batch, err := m.service.CreateBatch(ctx, id, ids, opts)
		return workMessage{managementResult: managementResult{batch: batch}, err: err}
	})
}

// Stream one file at a time. Only the UI loop can start the next request.
func (m *workspace) continueUploads() tea.Cmd {
	if len(m.selectedPaths) == 0 || !m.mutable() || m.ctx.Err() != nil {
		return nil
	}
	m.paused = false
	i := len(m.uploadedIDs)
	if i == len(m.selectedPaths) {
		return m.createBatch(m.uploadedIDs, m.attachOptions)
	}
	m.selected = i
	path := m.selectedPaths[i]
	expected := m.selectedInfo[path]
	stage := fmt.Sprintf("Uploading %d of %d… %s", i+1, len(m.selectedPaths), cleanLine(filepath.Base(path)))
	return m.start("batch-upload", stage, func(ctx context.Context) workMessage {
		file, err := m.service.UploadFile(ctx, path, expected)
		return workMessage{file: file, err: err}
	})
}

func (m *workspace) completeUploadStep(msg workMessage, cancelled bool) tea.Cmd {
	saved := msg.file != nil && strings.TrimSpace(msg.file.ID) != ""
	// A missing or repeated receipt cannot confirm that this path got its own file.
	duplicate := saved && slices.Contains(m.uploadedIDs, msg.file.ID)
	if duplicate || msg.kind == "batch-upload" && !saved && msg.err == nil {
		saved = false
		msg.err = &unconfirmedMutation{workspaceFailure("The API returned no distinct file ID.", msg.err)}
	}
	if saved {
		m.uploadedIDs = append(m.uploadedIDs, msg.file.ID)
		m.names[msg.file.ID] = msg.file.Filename
	}
	m.lastErr = nil
	if msg.err == nil && !cancelled {
		return m.continueUploads()
	}
	m.paused = true
	var uncertain *unconfirmedMutation
	m.uncertain = !saved && errors.As(msg.err, &uncertain)
	switch {
	case m.uncertain:
		m.lastErr = msg.err
		m.note = "Upload unconfirmed.\nCheck project Files."
		if msg.kind == "batch-create" {
			m.note = "Indexing unconfirmed.\nCheck store files."
		}
	case cancelled || errors.Is(msg.err, context.Canceled):
		m.note = "Stopped local work."
	default:
		m.fail(msg.err)
	}
	return nil
}

func (m *workspace) uploadReviewLines(lines []string) ([]string, string) {
	n := len(m.selectedPaths)
	title := fmt.Sprintf("Upload %d files for indexing", n)
	if n == 1 {
		title = "Upload 1 file for indexing"
	}
	footer := "↑↓ review · Enter upload · Esc back"
	if m.paused {
		title = fmt.Sprintf("%d of %d uploaded to Files", len(m.uploadedIDs), n)
		footer = "↑↓ review · r resume · Esc back"
		if !m.canResumeUploads() {
			footer = "↑↓ review · Esc back"
		}
	}
	lines = append(lines, m.heading(title))
	items := make([]string, n)
	for i, path := range m.selectedPaths {
		prefix := ""
		if i < len(m.uploadedIDs) {
			prefix = "✓ "
		}
		items[i] = prefix + pathTail(cleanLine(path), m.bodyWidth()-4)
	}
	return append(lines, m.listRows(items, m.selected, m.listBudget(lines, footer, 0), true, m.bodyWidth())...), footer
}
