package vectorstores

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-go/v4"
)

type workspaceWorkers struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func (w *workspaceWorkers) command(ctx context.Context, run func(context.Context) workMessage) tea.Cmd {
	return func() tea.Msg {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return nil
		}
		w.wg.Add(1)
		w.mu.Unlock()
		defer w.wg.Done()
		return run(ctx)
	}
}

type browserEntry struct {
	name      string
	directory bool
}
type retainedUpload struct {
	file, name string
	attached   bool
	options    AttachOptions
}
type workMessage struct {
	storeAction string
	copiedID    string
	confirmed   bool
	managementResult
	reset         bool
	id            uint64
	kind          string
	err           error
	stores        StorePage
	files         FilePage
	search        SearchPage
	store         *openai.VectorStore
	file          *openai.FileObject
	attached      *openai.VectorStoreFile
	statusChecks  int
	entries       []browserEntry
	directory     string
	directoryInfo os.FileInfo
}

// The search field and five store actions precede the match list in tab order.
const matchListFocus = 6

type workspace struct {
	directOpen     bool
	clipboard      storeClipboard
	renameFromList bool
	managementState
	uploadSelection
	ctx                                           context.Context
	service                                       Service
	errorMessage                                  func(error) string
	workers                                       workspaceWorkers
	width, height                                 int
	color, dark                                   bool
	decLineDrawing                                bool
	fullScreen                                    bool
	exitCode                                      int
	lastErr                                       error
	quit                                          bool
	page                                          string
	focus, selected, resultSelected, offset       int
	editor                                        textarea.Model
	query, submittedQuery, uploadPath, createName string
	pickedUpload                                  pickedUpload
	stores                                        []openai.VectorStore
	storesLoaded                                  bool
	store                                         *openai.VectorStore
	storeNext, fileNext                           string
	files                                         []openai.VectorStoreFile
	filesLoaded, uploadFromFiles                  bool
	results                                       []openai.VectorStoreSearchResponse
	moreResults, searched                         bool
	pendingFile, pendingName                      string
	pendingAttached                               bool
	retainedUploads                               map[string]retainedUpload
	names                                         map[string]string
	directory                                     string
	directoryInfo                                 os.FileInfo
	directoryEntries, entries                     []browserEntry
	browserFilter                                 string
	findingFile                                   bool
	passage                                       string
	passageLines                                  []string
	note                                          string
	busy, cancelling                              bool
	stage                                         string
	statusChecks                                  int
	seq                                           uint64
	cancel                                        context.CancelFunc
	lastMutation                                  time.Time
	retryNeedsInput                               bool
}

func newWorkspace(ctx context.Context, service Service, errorMessage func(error) string) *workspace {
	editor := textarea.New()
	editor.CharLimit = 0
	editor.ShowLineNumbers = false
	editor.Prompt = ""
	editor.SetWidth(60)
	editor.SetHeight(1)
	editor.KeyMap.Paste.SetEnabled(false)
	editor.KeyMap.CopySelection.SetEnabled(false)
	directory, err := os.Getwd()
	if err != nil {
		directory = "."
	}
	if errorMessage == nil {
		errorMessage = func(error) string { return "The request failed. Check your connection and API configuration." }
	}
	return &workspace{ctx: ctx, service: service, errorMessage: errorMessage, page: "stores",
		editor: editor, color: os.Getenv("NO_COLOR") == "", dark: true,
		names: make(map[string]string), retainedUploads: make(map[string]retainedUpload), directory: directory}
}

func (m *workspace) Init() tea.Cmd {
	if m.directOpen {
		return tea.Batch(tea.RequestBackgroundColor, m.enter("home"))
	}
	return tea.Batch(tea.RequestBackgroundColor, m.loadStores(false))
}

func (m *workspace) shutdown(cancel context.CancelFunc) {
	m.workers.mu.Lock()
	m.workers.closed = true
	cancel()
	if m.cancel != nil {
		m.cancel()
	}
	m.workers.mu.Unlock()
	m.workers.wg.Wait()
}

func (m *workspace) start(kind, stage string, run func(context.Context) workMessage) tea.Cmd {
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.seq++
	id := m.seq
	m.busy, m.cancelling, m.stage = true, false, stage
	m.note = ""
	return m.workers.command(ctx, func(ctx context.Context) workMessage {
		msg := run(ctx)
		msg.id, msg.kind = id, kind
		return msg
	})
}

func (m *workspace) loadStores(more bool) tea.Cmd {
	cursor := ""
	if more {
		cursor = m.storeNext
	}
	return m.start("stores", "Loading stores…", func(ctx context.Context) workMessage {
		page, err := m.service.ListStores(ctx, cursor)
		return workMessage{stores: page, err: err, reset: !more}
	})
}

func (m *workspace) loadFiles(more bool) tea.Cmd {
	cursor, id := "", m.store.ID
	batch := ""
	if m.page == "batchfiles" && m.batch != nil {
		batch = m.batch.ID
	}
	if more {
		cursor = m.fileNext
	}
	return m.start("files", "Loading files…", func(ctx context.Context) workMessage {
		if batch != "" {
			page, err := m.service.ListBatchFiles(ctx, id, batch, cursor)
			return workMessage{files: page, err: err, reset: !more}
		}
		page, err := m.service.ListFiles(ctx, id, cursor)
		return workMessage{files: page, err: err, reset: !more}
	})
}

func (m *workspace) enter(page string) tea.Cmd {
	m.saveInput()
	m.note = ""
	if page == "filter" {
		m.filterReturnFocus, m.filterReturnSelected = m.focus, m.selected
	}
	if m.store != nil {
		m.retainedUploads[m.store.ID] = retainedUpload{m.pendingFile, m.pendingName, m.pendingAttached, m.attachOptions}
	}
	m.page, m.focus, m.selected, m.offset = page, 0, 0, 0
	if page == "stores" {
		m.focus = m.firstStoreFocus()
		// Opening a store directly does not fetch the inventory until the user returns.
		if m.directOpen {
			m.focus = 0
			m.syncFocus()
			return m.loadStores(false)
		}
	}
	if (page == "files" || page == "batchfiles") && len(m.files) == 0 {
		m.focus = 1
		if !m.filesLoaded {
			m.focus = slices.Index(m.fileActions(), fileRefresh) + 1
		}
	}
	switch page {
	case "browse":
		m.findingFile = false
		if m.browserFilter != "" {
			m.filterFolder("")
		}
	case "filter":
		m.editor.SetValue(m.storeFilter)
		m.editor.Placeholder = "Name or ID"
	case "home":
		m.editor.SetValue(m.query)
		m.editor.Placeholder = "Type a question"
	case "create":
		m.editor.SetValue(m.createName)
		m.editor.Placeholder = "Name your vector store"
	case "upload":
		if m.pendingFile != "" {
			m.focus = 2 // Continue with the existing upload.
		}
		m.editor.SetValue(m.uploadPath)
		if m.pickedUpload.path != "" {
			m.editor.SetValue(cleanLine(m.pickedUpload.path))
		}
		m.editor.Placeholder = "Paste a file path"
	default:
		m.managementInput(page)
	}
	return m.syncFocus()
}

func (m *workspace) saveInput() {
	switch m.page {
	case "home":
		m.query = m.editor.Value()
	case "create":
		m.createName = m.editor.Value()
	case "upload":
		if m.pickedUpload.path == "" {
			m.uploadPath = m.editor.Value()
		}
	}
}

func (m *workspace) editing() bool {
	if m.page == "browse" {
		return m.focus == 0 && m.findingFile
	}
	if m.page == "upload" && m.pendingFile != "" {
		return false
	}
	_, form := managementForms[m.page]
	return m.focus == 0 && (m.page == "home" || m.page == "filter" || m.page == "create" || m.page == "duplicate" || m.page == "upload" || form)
}

func (m *workspace) syncFocus() tea.Cmd {
	if m.editing() {
		cmd := m.editor.Focus()
		m.layoutEditor()
		return cmd
	}
	m.editor.Blur()
	m.layoutEditor()
	return nil
}

func (m *workspace) focusCount() int {
	if _, form := managementForms[m.page]; form {
		return 3
	}
	switch m.page {
	case "files", "batchfiles":
		return 1 + len(m.fileActions())
	case "stores", "upload", "sources":
		return 5
	case "home":
		if len(m.results) > 0 {
			return 7
		}
		return 6
	case "browse":
		if len(m.selectedPaths) > 0 {
			return 4
		}
		return 3
	case "create":
		return 3
	default:
		return 1
	}
}

func (m *workspace) listLength() int {
	if menu := m.managementMenu(); menu != nil {
		return len(menu)
	}
	switch m.page {
	case "stores", "filter":
		return len(m.filteredStores())
	case "sources":
		return len(m.sourceFiles)
	case "files", "batchfiles":
		return len(m.files)
	case "upload-batches":
		return len(m.uploadBatches)
	case "upload-review":
		return len(m.selectedPaths)
	case "browse":
		return len(m.entries)
	case "home":
		return len(m.results)
	}
	return 0
}

const zoomKey = "ctrl+g"

func (m *workspace) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if m.quit {
		return m, nil
	}
	if key, ok := message.(tea.KeyPressMsg); ok && (key.String() == "ctrl+c" || key.Keystroke() == "ctrl+c") {
		m.quit, m.exitCode = true, 130
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}
	if msg, ok := message.(workMessage); ok && msg.kind == "copy-id" {
		m.finishStoreCopy(msg)
		if m.clipboard.quitAfterCopy {
			if msg.err != nil {
				m.lastErr = errors.Join(m.lastErr, workspaceFailure("Could not copy the store ID.", nil))
			}
			return m, m.quitNormally()
		}
		return m, nil
	}
	// Do not start another action after the user requests exit.
	if m.clipboard.quitAfterCopy {
		return m, nil
	}
	// Some terminal protocols include printable text alongside a modified key.
	// Handle zoom before the store finder can consume that text.
	if key, ok := message.(tea.KeyPressMsg); ok && key.Keystroke() == zoomKey {
		if !key.IsRepeat {
			m.fullScreen = !m.fullScreen
			m.reflow()
		}
		return m, nil
	}
	finderFocus := m.focusFinderForInput(message)
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.reflow()
		return m, nil
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		if m.page == "document" && len(m.documentFields) > 0 {
			m.layoutPassage()
		}
		return m, nil
	case workMessage:
		if msg.id != m.seq {
			return m, nil
		}
		return m, m.complete(msg)
	case tea.KeyPressMsg:
		key := msg.String()
		m.clipboard.notice = ""
		// Only suppress repeated Enter after a mutation. Deliberate navigation or
		// editing must remain responsive immediately after a successful request.
		if key != "enter" {
			m.lastMutation = time.Time{}
			if m.retryNeedsInput {
				page, focus := m.page, m.focus
				defer func() {
					if m.page != page || m.focus != focus {
						m.retryNeedsInput = false
					}
				}()
			}
		}
		if m.busy {
			if key == "esc" {
				m.cancelling = true
				m.cancel()
				m.stage = "Stopping local work…"
			}
			return m, nil
		}
		if m.page == "browse" && m.width >= 40 && m.height >= 12 {
			if cmd, handled := m.browserFilterKey(key); handled {
				return m, cmd
			}
		}
		if key == "q" && !m.editing() {
			return m, m.quitNormally()
		}
		if key == "esc" {
			return m, m.back()
		}
		if m.width < 40 || m.height < 12 {
			return m, nil
		}
		if m.page == "filter" && (key == "down" || key == "tab" || key == "shift+tab") {
			return m, m.applyStoreFilter()
		}
		if m.page == "upload-review" && (key == "y" || key == "r") {
			// Modified keys can carry printable text. Require a plain key for either write.
			if msg.Keystroke() != key {
				return m, nil
			}
			if key == "y" && !m.paused && !msg.IsRepeat {
				return m, m.continueUploads()
			}
		}
		switch key {
		case "/":
			if m.page == "stores" {
				return m, m.enter("filter")
			}
		case "tab", "shift+tab":
			if m.page == "files" || m.page == "batchfiles" || m.page == "browse" {
				return m, m.moveListFocus(key)
			}
			delta := 1
			if key == "shift+tab" {
				delta = -1
			}
			if m.page == "stores" {
				m.focus = m.nextStoreFocus(delta)
			} else if m.page == "upload" && m.pendingFile != "" {
				actions := m.focusCount() - 1
				m.focus = 1 + (m.focus-1+delta+actions)%actions
			} else {
				m.focus = (m.focus + delta + m.focusCount()) % m.focusCount()
			}
			return m, m.syncFocus()
		case "c":
			if store := m.storeShortcutTarget(); store != nil && !msg.IsRepeat && msg.Keystroke() == "c" {
				return m, m.copyStoreID(store.ID)
			}
		case "d":
			if m.page == "stores" && m.focus == 0 && !msg.IsRepeat && msg.Keystroke() == "d" {
				return m, m.openSelectedStore("duplicate")
			}
		case "y":
			if m.page == "document" && m.documentBack == "duplicate" && !msg.IsRepeat && msg.Keystroke() == "y" {
				return m, m.duplicateStore()
			}
		case "r":
			if m.page == "stores" && m.focus == 0 && !msg.IsRepeat && msg.Keystroke() == "r" {
				return m, m.openSelectedStore("rename")
			}
			if m.page == "upload-review" && m.canResumeUploads() && !msg.IsRepeat {
				return m, m.continueUploads()
			}
		case "enter":
			if m.retryNeedsInput || !m.lastMutation.IsZero() && time.Since(m.lastMutation) < 750*time.Millisecond {
				return m, nil
			}
			return m, m.activate()
		case "home", "end":
			if m.page == "passage" || m.page == "document" {
				m.offset = 0
				if key == "end" {
					m.offset = max(0, len(m.passageLines)-m.passageRows())
				}
				return m, nil
			}
		case "up", "down", "pgup", "pgdown":
			if key == "up" || key == "down" {
				if cmd, handled := m.navigate(key); handled {
					return m, cmd
				}
			}
			if !m.editing() {
				delta := 1
				if key == "up" || key == "pgup" {
					delta = -1
				}
				if key == "pgup" || key == "pgdown" {
					delta *= max(1, m.height-9)
				}
				if m.page == "passage" || m.page == "document" {
					m.offset = max(0, min(max(0, len(m.passageLines)-m.passageRows()), m.offset+delta))
				} else if m.focus == 0 || m.page == "home" && m.focus == matchListFocus {
					if m.page == "home" {
						m.resultSelected = max(0, min(m.listLength()-1, m.resultSelected+delta))
					} else {
						m.selected = max(0, min(m.listLength()-1, m.selected+delta))
					}
				}
				return m, nil
			}
		case "left", "right":
			if cmd, handled := m.navigate(key); handled {
				return m, cmd
			}
		}
	}
	if m.editing() && !m.busy {
		if paste, ok := message.(tea.PasteMsg); ok {
			m.lastMutation = time.Time{}
			if m.page == "upload" {
				// A copied line ending is not part of the path. Keep literal filename spaces.
				paste.Content = strings.TrimRight(paste.Content, "\r\n")
			}
			paste.Content = strings.ReplaceAll(strings.ReplaceAll(paste.Content, "\r", ""), "\n", " ")
			message = paste
		}
		var cmd tea.Cmd
		previous := m.editor.Value()
		m.editor, cmd = m.editor.Update(message)
		if m.editor.Value() != previous {
			m.retryNeedsInput = false
			if m.page == "browse" {
				m.filterFolder(m.editor.Value())
			}
			if m.page == "upload" {
				m.pickedUpload = pickedUpload{}
			}
		}
		m.saveInput()
		return m, tea.Batch(finderFocus, cmd)
	}
	return m, nil
}

func (m *workspace) quitNormally() tea.Cmd {
	if m.clipboard.pending {
		m.clipboard.quitAfterCopy = true
		return nil
	}
	m.quit = true
	return tea.Quit
}

func (m *workspace) back() tea.Cmd {
	switch m.page {
	case "passage":
		m.page, m.focus, m.offset = "home", matchListFocus, 0
		return m.syncFocus()
	case "document":
		return m.enter(m.documentBack)
	case "filter":
		cmd := m.enter("stores")
		m.focus, m.selected = m.filterReturnFocus, m.filterReturnSelected
		return cmd
	case "duplicate":
		return m.returnToStoreList("")
	case "rename":
		if m.renameFromList {
			return m.returnToStoreList("")
		}
		return m.enter("manage")
	case "expiration", "metadata", "open-batch", "delete-store", "sources":
		return m.enter("manage")
	case "attributes", "remove-file":
		return m.enter("file")
	case "file":
		return m.enter(m.fileOrigin)
	case "batchfiles", "cancel-batch":
		return m.enter("batch")
	case "batch":
		if len(m.uploadBatches) > 0 {
			m.uploadBatches[m.batchIndex] = m.batch
			cmd := m.enter("upload-batches")
			m.selected = m.batchIndex
			return cmd
		}
		return m.enter("manage")
	case "upload-batches":
		m.uploadBatches = nil
		return m.enter("manage")
	case "attach-options":
		return m.enter(m.optionsBack)
	case "stores":
		return m.quitNormally()
	case "upload-review":
		if len(m.uploadBatches) > 0 {
			return m.finishBatches("Confirmed batches only.\nCheck store files before retrying.")
		}
		if len(m.uploadedIDs) > 0 || m.uncertain {
			m.uploadSelection = uploadSelection{}
			return m.enterWithNote("upload", "Check project Files for saved uploads.")
		}
		m.paused = false
		return m.enter("browse")
	case "browse":
		m.uploadSelection = uploadSelection{}
		return m.enter("upload")
	case "upload":
		if m.uploadFromFiles {
			m.uploadFromFiles = false
			return m.enter("files")
		}
		return m.enter("home")
	case "home":
		if m.focus == matchListFocus {
			m.focus = 0
			return m.syncFocus()
		}
		return m.enter("stores")
	case "create":
		return m.enter("stores")
	default:
		return m.enter("home")
	}
}

func (m *workspace) activate() tea.Cmd {
	if cmd, handled := m.activateManagement(); handled {
		return cmd
	}
	switch m.page {
	case "filter":
		return m.applyStoreFilter()
	case "stores":
		switch m.focus {
		case 0:
			return m.openSelectedStore("")
		case 1:
			return m.enter("create")
		case 2:
			return m.loadStores(false)
		case 3:
			if m.storeNext != "" {
				return m.loadStores(true)
			}
		case storeFinderFocus:
			return m.enter("filter")
		}
	case "duplicate":
		return m.reviewDuplicate()
	case "create":
		if m.focus == 0 {
			m.focus = 1
			return m.syncFocus()
		}
		if m.focus == 2 {
			return m.back()
		}
		name := strings.TrimSpace(m.editor.Value())
		if name == "" {
			m.note = "Enter a store name."
			m.focus = 0
			return m.syncFocus()
		}
		return m.start("create", "Creating store…", func(ctx context.Context) workMessage {
			store, err := m.service.CreateStore(ctx, name)
			return workMessage{store: store, err: err}
		})
	case "home":
		switch m.focus {
		case 0, 1:
			query, id := m.editor.Value(), m.store.ID
			if strings.TrimSpace(query) == "" {
				m.note = "Enter a search question."
				return nil
			}
			m.query, m.submittedQuery = query, query
			m.results, m.searched, m.moreResults, m.resultSelected = nil, false, false, 0
			return m.start("search", "Searching files…", func(ctx context.Context) workMessage {
				result, err := m.service.Search(ctx, id, query)
				return workMessage{search: result, err: err}
			})
		case 2:
			if !m.mutable() {
				return nil
			}
			m.uploadFromFiles = false
			return m.enter("upload")
		case 3:
			return m.openFileList("files")
		case 4:
			return m.enter("stores")
		case matchListFocus:
			result := m.results[m.resultSelected]
			var parts []string
			for _, content := range result.Content {
				parts = append(parts, content.Text)
			}
			m.passage = strings.Join(parts, "\n\n")
			m.layoutPassage()
			return m.enter("passage")
		}
	case "upload":
		switch m.focus {
		case 0:
			m.focus = 2
			return m.syncFocus()
		case 1:
			if m.pendingFile != "" {
				m.note = "Source file " + cleanLine(m.pendingFile) + " remains in Files storage."
				m.pendingFile, m.pendingName, m.uploadPath = "", "", ""
				m.pickedUpload = pickedUpload{}
				m.pendingAttached = false
				m.attachOptions = AttachOptions{}
				m.editor.SetValue("")
				return nil
			}
			m.enter("browse")
			return m.readDirectory(m.directory)
		case 2:
			if !m.mutable() {
				return nil
			}
			if m.pendingFile != "" {
				return m.checkAttachment()
			}
			path := m.editor.Value()
			if m.pickedUpload.path != "" {
				path = m.pickedUpload.path
			}
			if strings.TrimSpace(path) == "" {
				m.note = "Choose a file first."
				return nil
			}
			if strings.HasPrefix(path, "~/") {
				home, err := os.UserHomeDir()
				if err != nil {
					m.fail(errors.New("home directory unavailable"))
					return nil
				}
				path = filepath.Join(home, path[2:])
			}
			m.uploadPath = m.editor.Value()
			m.pendingName = filepath.Base(path)
			expected := m.pickedUpload.info
			return m.start("upload", "Uploading file…", func(ctx context.Context) workMessage {
				file, err := m.service.UploadFile(ctx, path, expected)
				return workMessage{file: file, err: err}
			})
		case 3:
			return m.back()
		}
	case "files", "batchfiles":
		return m.activateFileList()
	case "upload-batches":
		m.batchIndex = m.selected
		m.batch = m.uploadBatches[m.batchIndex]
		return m.enter("batch")
	case "browse":
		switch m.focus {
		case 3:
			return m.enter("upload-review")
		case 0:
			if len(m.entries) == 0 {
				return nil
			}
			entry := m.entries[m.selected]
			path := filepath.Join(m.directory, entry.name)
			if entry.directory {
				return m.readDirectory(path)
			}
			if len(m.selectedPaths) > 0 {
				return m.enter("upload-review")
			}
			info := m.browserFileInfo(entry.name)
			if info == nil {
				return nil
			}
			m.uploadPath = path
			m.pickedUpload = pickedUpload{path, info}
			m.enter("upload")
			m.focus = 2
			return m.syncFocus()
		case 1:
			return m.readDirectory(filepath.Dir(m.directory))
		case 2:
			return m.back()
		}
	}
	return nil
}

// Keep filtering local to the loaded folder. Preserve exact filenames for selection.
func (m *workspace) filterFolder(query string) {
	m.browserFilter, m.selected = query, 0
	query = strings.ToLower(query)
	includeHidden := strings.HasPrefix(query, ".")
	m.entries = m.entries[:0]
	for _, entry := range m.directoryEntries {
		if strings.HasPrefix(entry.name, ".") && !includeHidden {
			continue
		}
		if query == "" || query == "." || strings.Contains(strings.ToLower(entry.name), query) {
			m.entries = append(m.entries, entry)
		}
	}
}

func (m *workspace) readDirectory(path string) tea.Cmd {
	return m.start("browse", "Reading folder…", func(ctx context.Context) workMessage {
		failed := func(err error) workMessage {
			return workMessage{err: workspaceFailure("Could not read this folder. Choose another folder or enter a file path.", err)}
		}
		before, err := os.Lstat(path)
		if err != nil || !before.IsDir() {
			return failed(err)
		}
		folder, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return failed(err)
		}
		defer folder.Close()
		info, err := folder.Stat()
		if err != nil || !os.SameFile(before, info) {
			return failed(err)
		}
		entries, err := folder.ReadDir(-1)
		if err != nil {
			return failed(err)
		}
		result := make([]browserEntry, 0, len(entries))
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return workMessage{err: err}
			}
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			result = append(result, browserEntry{entry.Name(), entry.IsDir()})
		}
		sort.SliceStable(result, func(i, j int) bool {
			if result[i].directory != result[j].directory {
				return result[i].directory
			}
			return result[i].name < result[j].name
		})
		return workMessage{entries: result, directory: path, directoryInfo: info}
	})
}

func (m *workspace) attach() tea.Cmd {
	id, file := m.store.ID, m.pendingFile
	opts := m.attachOptions
	return m.start("attach", "Attaching file…", func(ctx context.Context) workMessage {
		result, err := m.service.AttachFile(ctx, id, file, opts)
		return workMessage{attached: result, err: err}
	})
}

// A manual retry checks remote state before sending another attachment request.
func (m *workspace) checkAttachment() tea.Cmd {
	id, file := m.store.ID, m.pendingFile
	return m.start("check", "Checking attachment…", func(ctx context.Context) workMessage {
		result, err := m.service.GetFile(ctx, id, file)
		var apierr *openai.Error
		if errors.As(err, &apierr) && apierr.StatusCode == 404 {
			return workMessage{}
		}
		return workMessage{attached: result, err: err, statusChecks: 1}
	})
}

const indexingStage = "Indexing file…"

func (m *workspace) pollFile(kind, file string, statusChecks int, delay bool) tea.Cmd {
	id := m.store.ID
	m.statusChecks = statusChecks
	return m.start(kind, indexingStage, func(ctx context.Context) workMessage {
		if delay {
			timer := time.NewTimer(time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return workMessage{err: ctx.Err()}
			case <-timer.C:
			}
		}
		result, err := m.service.GetFile(ctx, id, file)
		return workMessage{attached: result, err: err, statusChecks: statusChecks + 1}
	})
}

func (m *workspace) fail(err error) {
	m.lastErr = err
	m.note = m.errorMessage(err)
}

// Keep the list in sync with store details returned by the API.
func (m *workspace) setStore(store *openai.VectorStore) {
	m.store = store
	for i := range m.stores {
		if m.stores[i].ID == store.ID {
			m.stores[i] = *store
			return
		}
	}
}

func (m *workspace) selectStore(store *openai.VectorStore) {
	if m.store == nil || m.store.ID != store.ID {
		if m.store != nil {
			m.retainedUploads[m.store.ID] = retainedUpload{m.pendingFile, m.pendingName, m.pendingAttached, m.attachOptions}
		}
		filter := m.storeFilter
		m.managementState = managementState{storeFilter: filter}
		m.results, m.files = nil, nil
		m.fileNext = ""
		m.query, m.submittedQuery = "", ""
		retained := m.retainedUploads[store.ID]
		m.pendingFile, m.pendingName, m.pendingAttached = retained.file, retained.name, retained.attached
		m.attachOptions = retained.options
		m.searched, m.moreResults = false, false
	}
	m.setStore(store)
	// Avoid saving the previous screen's draft over a freshly selected store.
	m.page = ""
}

func (m *workspace) setFile(file *openai.VectorStoreFile) {
	m.file = file
	for i := range m.files {
		if m.files[i].ID == file.ID {
			m.files[i] = *file
			return
		}
	}
}

func (m *workspace) complete(msg workMessage) tea.Cmd {
	cancelled := m.cancelling
	// Keep the indexing receipt if the follow-up list request fails or is stopped.
	if msg.kind == "files" && m.note != "" && (msg.err != nil || cancelled) {
		receipt := m.note
		defer func() { m.note = receipt + "\n" + m.note }()
	}
	mutation := msg.kind == "create" || msg.kind == "duplicate" || msg.kind == "batch-upload" || msg.kind == "upload" || msg.kind == "attach" || managementMutation(msg.kind)
	if mutation {
		// An unsuccessful response can still mean that the server applied the write.
		m.lastMutation = time.Now()
	}
	m.busy, m.cancelling = false, false
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if msg.kind == "duplicate" {
		return m.finishDuplicate(msg)
	}
	if m.page == "upload-review" && (msg.kind == "batch-upload" || msg.kind == "batch-create") {
		return m.completeUploadStep(msg, cancelled)
	}
	if msg.kind == "upload" && msg.file != nil && msg.file.ID != "" {
		m.pendingFile = msg.file.ID
		m.names[msg.file.ID] = msg.file.Filename
		m.pendingAttached = false
	}
	if msg.err != nil {
		if cancelled || errors.Is(msg.err, context.Canceled) {
			m.note = "Stopped local work."
			if mutation && msg.kind != "create" && msg.kind != "upload" {
				m.note += " The server may have completed the request. Check before retrying."
			}
			if msg.kind == "index" || msg.kind == "watch" {
				m.note += " Remote indexing continues."
			}
		} else {
			m.fail(msg.err)
			if msg.kind == "browse" && len(m.entries) == 0 {
				m.focus = 1
			}
			if msg.kind == "stores" && !m.storesLoaded && len(m.stores) == 0 {
				m.focus = 2 // Refresh stores. An unsuccessful list does not mean the project is empty.
			}
			if managementMutation(msg.kind) {
				m.note = "Check remote state before retrying.\n" + m.note
			}
		}
		var uncertain *unconfirmedMutation
		switch {
		case msg.kind == "upload" && m.pendingFile != "":
			m.note = "Your file uploaded. You can use the same file.\n" + m.note
		case msg.kind != "batch-create" && errors.As(msg.err, &uncertain):
			m.retryNeedsInput = true
			if msg.kind == "create" {
				m.note = "Refresh stores before retrying. The store may already exist. " + m.note
			} else {
				m.note = "Check project Files before retrying. The file may already exist. " + m.note
			}
		}
		return nil
	}
	m.lastErr = nil
	if cancelled && !mutation {
		m.note = "Stopped local work."
		switch msg.kind {
		case "watch":
			m.note = "Stopped waiting. Remote indexing continues."
		case "check", "index":
			m.note = "Stopped waiting. Remote indexing may continue."
		}
		return nil
	}
	if cmd, handled := m.completeManagement(msg); handled {
		return cmd
	}
	switch msg.kind {
	case "watch":
		if msg.attached == nil {
			m.fail(workspaceFailure("The API returned no file status. Refresh Files to try again.", nil))
			return nil
		}
		m.setFile(msg.attached)
		if msg.attached.Status == "in_progress" {
			return m.pollFile("watch", msg.attached.ID, msg.statusChecks, true)
		}
		m.selected = 0
		if msg.attached.Status == "completed" {
			m.note = "File indexed. Ready to search.\n" + cleanLine(msg.attached.ID)
		} else {
			m.note = "File " + cleanLine(msg.attached.ID) + ": " + cleanLine(string(msg.attached.Status))
			m.lastErr = workspaceFailure("File indexing did not complete. Check the file status before searching.", nil)
			if msg.attached.Status != "failed" && msg.attached.Status != "cancelled" {
				m.note = "The API returned an unrecognized file indexing status."
			}
		}
		return nil
	case "upload":
		if msg.file == nil || msg.file.ID == "" {
			m.fail(workspaceFailure("The upload returned no file ID. Check Files storage before retrying.", nil))
			return nil
		}
		if cancelled {
			m.note = "Your file uploaded. Choose Attach uploaded file to continue."
			return nil
		}
		return m.attach()
	case "check", "attach", "index":
		if cancelled {
			m.note = "Stopped waiting. Remote indexing may continue."
			return nil
		}
		if msg.kind == "check" && msg.attached == nil {
			return m.attach()
		}
		if msg.attached == nil {
			m.fail(workspaceFailure("The API returned no attachment. Check Files before retrying.", nil))
			return nil
		}
		m.pendingAttached = true
		switch msg.attached.Status {
		case "in_progress":
			return m.pollFile("index", m.pendingFile, msg.statusChecks, true)
		case "completed":
			name := cleanLine(m.pendingName)
			m.pendingFile, m.pendingName = "", ""
			m.pendingAttached = false
			m.attachOptions = AttachOptions{}
			m.uploadPath, m.pickedUpload = "", pickedUpload{}
			m.editor.SetValue("")
			// The store snapshot predates this attachment. Refresh it before showing a total.
			m.store.FileCounts = openai.VectorStoreFileCounts{}
			m.setStore(m.store)
			m.lastMutation = time.Now()
			if m.uploadFromFiles {
				m.uploadFromFiles = false
				m.filesLoaded = false // The cached list predates the confirmed attachment.
				m.enter("files")
				cmd := m.loadFiles(false)
				m.note = strings.TrimSpace("File indexed. " + name)
				return cmd
			}
			return m.enterWithNote("home", strings.TrimSpace("File indexed. Ready to search.\n"+name))
		case "failed", "cancelled":
			m.lastErr = errors.New("file indexing did not complete")
			if msg.attached.Status == "cancelled" {
				m.note = "Indexing stopped. Open Files to check the attachment."
			} else {
				m.note = "Your file uploaded, but indexing failed. Open Files for details."
			}
			m.pendingFile, m.pendingName = "", ""
			m.pendingAttached = false
			m.attachOptions = AttachOptions{}
			m.uploadPath, m.pickedUpload = "", pickedUpload{}
			m.editor.SetValue("")
			m.focus = 3 // Back to this store without uploading the same file again.
		default:
			m.fail(errors.New("unrecognized file indexing status"))
		}
		return nil
	case "create", "store":
		if msg.store == nil || msg.store.ID == "" {
			m.fail(workspaceFailure("The API returned no store ID. Refresh stores before retrying.", nil))
			return nil
		}
		m.selectStore(msg.store)
		if msg.kind == "create" {
			m.stores = append([]openai.VectorStore{*msg.store}, m.stores...)
			m.createName = ""
		}
		if msg.storeAction != "" {
			if !m.mutable() {
				return m.returnToStoreList(m.note)
			}
			if msg.storeAction == "duplicate" {
				m.editor.SetValue("")
				m.editor.Placeholder = "Name the new store"
			} else {
				m.renameFromList = true
			}
			return m.enter(msg.storeAction)
		}
		if msg.kind == "create" {
			return m.enterWithNote("home", "Store created.")
		}
		return m.enter("home")
	}
	switch msg.kind {
	case "stores":
		if !m.storesLoaded && m.focus == 2 {
			m.focus = 0
		}
		m.storesLoaded = true
		if msg.reset {
			m.stores = nil
			m.selected = 0
		}
		m.stores = append(m.stores, msg.stores.Stores...)
		if m.directOpen {
			m.directOpen = false
			m.selectCurrentStore()
		}
		m.storeNext = msg.stores.Next
		if m.focus == 3 && m.storeNext == "" {
			m.focus = 0
		}
		if m.focus == 0 {
			m.focus = m.firstStoreFocus()
		}
	case "files":
		m.completeFileList(msg)
	case "search":
		m.results, m.moreResults, m.searched = msg.search.Results, msg.search.More, true
		for _, result := range m.results {
			m.names[result.FileID] = result.Filename
		}
		m.focus = 0
		if len(m.results) > 0 {
			m.focus = matchListFocus
		}
		return m.syncFocus()
	case "browse":
		m.directoryEntries, m.directory = msg.entries, msg.directory
		m.directoryInfo = msg.directoryInfo
		m.findingFile = false
		m.filterFolder("")
		if len(m.entries) == 0 {
			m.focus = 1
		}
		return m.syncFocus()
	}
	return nil
}
