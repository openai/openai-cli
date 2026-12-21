package vectorstores

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-go/v4"
)

// The file_batches endpoint accepts at most 2,000 file IDs per request.
const maxUploadBatchFiles = 2000

type uploadSelection struct {
	selectedPaths []string
	selectedInfo  map[string]os.FileInfo
	// Successful uploads form a prefix. Keep their IDs if a later upload fails.
	uploadedIDs       []string
	receivedIDs       map[string]bool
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
		start := len(m.uploadBatches) * maxUploadBatchFiles
		end := start + min(maxUploadBatchFiles, i-start)
		cmd := m.createBatch(m.uploadedIDs[start:end], m.attachOptions)
		if i > maxUploadBatchFiles {
			m.stage = fmt.Sprintf("Submitting batch %d of %d…", len(m.uploadBatches)+1, uploadBatchCount(i))
		}
		return cmd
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
	if msg.kind == "batch-create" && msg.err == nil {
		for _, batch := range m.uploadBatches {
			if batch.ID == msg.batch.ID {
				msg.err = &unconfirmedMutation{workspaceFailure("The API repeated a batch ID.", nil)}
				break
			}
		}
		if msg.err == nil {
			m.lastErr = nil
			m.batch = msg.batch
			m.files, m.fileNext, m.filesLoaded = nil, "", false
			m.store.FileCounts = openai.VectorStoreFileCounts{}
			m.setStore(m.store)
			if len(m.selectedPaths) <= maxUploadBatchFiles {
				m.resetLocalUpload()
				return m.enterWithNote("batch", "Batch status: "+cleanLine(string(msg.batch.Status)))
			}
			m.uploadBatches = append(m.uploadBatches, msg.batch)
			if len(m.uploadBatches) == uploadBatchCount(len(m.selectedPaths)) {
				return m.finishBatches("Submitted all batches.")
			}
		}
	}
	saved := msg.file != nil && strings.TrimSpace(msg.file.ID) != ""
	// A missing or repeated receipt cannot confirm that this path got its own file.
	duplicate := saved && m.receivedIDs[msg.file.ID]
	if duplicate || msg.kind == "batch-upload" && !saved && msg.err == nil {
		saved = false
		msg.err = &unconfirmedMutation{workspaceFailure("The API returned no distinct file ID.", msg.err)}
	}
	if saved {
		if m.receivedIDs == nil {
			m.receivedIDs = make(map[string]bool)
		}
		m.receivedIDs[msg.file.ID] = true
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

func uploadBatchCount(n int) int {
	return 1 + (n-1)/maxUploadBatchFiles
}

func (m *workspace) resetLocalUpload() {
	m.uploadSelection = uploadSelection{}
	m.attachOptions = AttachOptions{}
	m.uploadPath, m.pickedUpload, m.uploadFromFiles = "", pickedUpload{}, false
}

func (m *workspace) finishBatches(note string) tea.Cmd {
	m.resetLocalUpload()
	return m.enterWithNote("upload-batches", note)
}

func (m *workspace) uploadBatchLines(lines []string) ([]string, string) {
	footer := "↑↓ choose · Enter open batch · Esc back"
	lines = append(lines, m.heading("Indexing batches"))
	rows := m.visibleRows(len(m.uploadBatches), m.selected, m.listBudget(lines, footer, 0), true, m.bodyWidth(), func(i int) string {
		batch := m.uploadBatches[i]
		return fmt.Sprintf("%d  %s  %s", i+1, cleanLine(string(batch.Status)), cleanLine(batch.ID))
	})
	return append(lines, rows...), footer
}

func (m *workspace) uploadReviewLines(lines []string) ([]string, string) {
	n := len(m.selectedPaths)
	title := fmt.Sprintf("Upload %d files for indexing", n)
	if n == 1 {
		title = "Upload 1 file for indexing"
	}
	footer := "↑↓ review · y upload · Esc back"
	if m.paused {
		title = fmt.Sprintf("%d of %d uploaded to Files", len(m.uploadedIDs), n)
		footer = "↑↓ review · r resume · Esc back"
		if !m.canResumeUploads() {
			footer = "↑↓ review · Esc back"
		}
	}
	lines = append(lines, m.heading(title))
	if n > maxUploadBatchFiles {
		lines = append(lines, m.muted().Render(fmt.Sprintf("%d of %d batches submitted", len(m.uploadBatches), uploadBatchCount(n))))
	}
	rows := m.visibleRows(n, m.selected, m.listBudget(lines, footer, 0), true, m.bodyWidth(), func(i int) string {
		path := m.selectedPaths[i]
		prefix := ""
		if i < len(m.uploadedIDs) {
			prefix = "✓ "
		}
		return prefix + pathTail(cleanLine(path), m.bodyWidth()-4)
	})
	return append(lines, rows...), footer
}
