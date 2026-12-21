package images

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/imageoutput"
	"github.com/openai/openai-cli/internal/terminalimage"
)

// One row represents one saved variant. The record keeps its request and usage once.
type imageHistoryRow struct {
	entry   *imageHistoryEntry
	variant int
}

func (r imageHistoryRow) file() imageHistoryFile { return r.entry.Files[r.variant] }
func (r imageHistoryRow) saved() imageoutput.SavedImage {
	f := r.file()
	b, _ := hex.DecodeString(f.SHA256)
	return imageoutput.SavedImage{Path: f.Path, SHA256: [sha256.Size]byte(b)}
}

type imageHistoryPanel struct {
	store         imageHistoryStore
	entries       []imageHistoryEntry
	rows          []imageHistoryRow
	index, offset int
	pinned        *imageHistoryRow
	zoom          int
	mode, notice  string
	preview       []string
	job           uint64
	cancel        context.CancelFunc
}
type historyLoaded struct {
	panel   *imageHistoryPanel
	entries []imageHistoryEntry
	err     error
}
type historyPreview struct {
	panel *imageHistoryPanel
	job   uint64
	lines []string
	err   error
}
type historyEditVerified struct {
	panel *imageHistoryPanel
	job   uint64
	path  string
	claim func() bool
	err   error
}
type historyRestored struct {
	panel *imageHistoryPanel
	err   error
}

func (h *imageHistoryPanel) setEntries(entries []imageHistoryEntry) {
	h.entries = entries
	h.rows = nil
	for i := range entries {
		for j := range entries[i].Files {
			h.rows = append(h.rows, imageHistoryRow{&entries[i], j})
		}
	}
	h.index = max(0, min(h.index, len(h.rows)-1))
	h.offset = 0
}
func (p *imagePickerInline) historyMessages(msg tea.Msg) (bool, tea.Cmd) {
	w := p.workspace
	h := w.history
	switch msg := msg.(type) {
	case historyLoaded:
		if h == msg.panel {
			h.mode = "list"
			h.setEntries(msg.entries)
			if msg.err != nil {
				h.notice = "Could not read private image history."
			}
		}
	case historyPreview:
		if h == msg.panel && h.job == msg.job {
			h.mode = "view"
			h.preview = msg.lines
			if msg.err != nil {
				h.notice = "Preview unavailable. The saved file may have changed."
				h.preview = nil
			}
		}
	case historyEditVerified:
		if h == msg.panel && h.job == msg.job {
			defer h.cancel()
			h.mode = "list"
			if msg.err != nil || !msg.claim() {
				h.notice = "Could not copy the saved image. Check the file and local storage."
			} else if err := p.model.stageHistoryOutput(msg.path); err != nil {
				os.RemoveAll(filepath.Dir(msg.path))
				h.notice = err.Error()
			} else {
				p.closeImageHistory()
			}
		}
	case historyRestored:
		if h == msg.panel {
			h.mode = "list"
			if msg.err != nil {
				h.notice = "Could not restore all selected results."
			} else {
				p.closeImageHistory()
				p.model.focus = "images"
			}
		}
	default:
		return false, nil
	}
	return true, nil
}
func (p *imagePickerInline) closeImageHistory() {
	w := p.workspace
	if w.history != nil && w.history.cancel != nil {
		w.history.cancel()
	}
	w.history = nil
}
func (p *imagePickerInline) historyKey(key string) (bool, tea.Cmd) {
	w := p.workspace
	h := w.history
	if h == nil {
		if key == "delete" && !p.busy && (w.expanded || p.model.focus == "images") && len(w.images) > 0 {
			w.removeSelectedGalleryImage(p.model)
			return true, nil
		}
		if p.busy || key != "ctrl+y" || p.model.folder.busy != "" {
			return false, nil
		}
		store, err := imageHistoryFor(w.root)
		if err != nil {
			p.model.setNote("Could not locate image history.", imageWarning)
			return true, nil
		}
		h = &imageHistoryPanel{store: store, mode: "load", zoom: 1}
		w.history = h
		ctx, cancel := context.WithCancel(w.context)
		h.cancel = cancel
		return true, func() tea.Msg {
			defer cancel()
			entries, err := store.list(ctx, true)
			return historyLoaded{h, entries, err}
		}
	}
	if key == "ctrl+c" {
		p.closeImageHistory()
		return false, nil
	}
	if h.mode == "restore" {
		return true, nil
	}
	if key == "esc" || key == "ctrl+y" {
		if h.mode == "list" || key == "ctrl+y" || h.mode == "load" {
			p.closeImageHistory()
		} else {
			if h.cancel != nil {
				h.cancel()
			}
			h.job++
			h.mode = "list"
			h.notice = ""
			h.offset = 0
		}
		return true, nil
	}
	if h.mode == "load" || h.mode == "verify" {
		return true, nil
	}
	if h.mode == "clear" || h.mode == "remove" {
		if key == "y" {
			var err error
			if h.mode == "clear" {
				err = h.store.clear(w.context, h.entries)
			} else if len(h.rows) > 0 {
				err = h.store.remove(h.rows[h.index].entry.ID)
			}
			if err != nil {
				h.notice = "Could not remove every selected record."
			}
			records, listErr := h.store.list(w.context, true)
			h.setEntries(records)
			if listErr != nil {
				h.notice = "Could not read private image history."
			}
			h.pinned = nil
		}
		h.mode = "list"
		return true, nil
	}
	if h.mode == "list" && key == "x" {
		w.clearHistoryGallery(p.model)
		h.notice = "Gallery cleared. History and saved files are kept."
		return true, nil
	}
	if len(h.rows) == 0 {
		return true, nil
	}
	row := h.rows[h.index]
	switch h.mode {
	case "details":
		switch key {
		case "up":
			h.offset = max(0, h.offset-1)
		case "down":
			h.offset++
		case "pgup":
			h.offset = max(0, h.offset-p.model.height+4)
		case "pgdown":
			h.offset += max(1, p.model.height-4)
		}
	case "view", "render":
		switch key {
		case "+", "=":
			h.zoom = min(16, h.zoom*2)
		case "-":
			h.zoom = max(1, h.zoom/2)
		default:
			return true, nil
		}
		return true, p.historyRender()
	default:
		h.notice = ""
		switch key {
		case "up", "k":
			h.index = max(0, h.index-1)
		case "down", "j":
			h.index = min(len(h.rows)-1, h.index+1)
		case "pgup":
			h.index = max(0, h.index-max(1, p.model.height-5))
		case "pgdown":
			h.index = min(len(h.rows)-1, h.index+max(1, p.model.height-5))
		case "home":
			h.index = 0
		case "end":
			h.index = len(h.rows) - 1
		case "enter", "d":
			h.mode = "details"
			h.offset = 0
		case "p":
			if h.pinned != nil && h.pinned.file() == row.file() {
				h.pinned = nil
			} else {
				h.pinned = &row
			}
		case "v":
			h.zoom = 1
			return true, p.historyRender()
		case "r":
			if err := p.model.restoreHistoryDraft(*row.entry); err != nil {
				h.notice = err.Error()
			} else {
				p.closeImageHistory()
			}
		case "e":
			file := row.file()
			ctx, cancel := context.WithCancel(w.context)
			h.cancel = cancel
			h.job++
			job := h.job
			h.mode = "verify"
			return true, func() tea.Msg {
				path, claim, err := snapshotHistoryEdit(ctx, file)
				return historyEditVerified{panel: h, job: job, path: path, claim: claim, err: err}
			}
		case "g", "a":
			rows := []imageHistoryRow{row}
			if key == "a" {
				rows = h.rows
			}
			seen := map[string]bool{}
			for _, existing := range w.images {
				seen[existing.file.Path] = true
			}
			var selection []imageHistoryRow
			for _, r := range rows {
				if !seen[r.file().Path] {
					selection = append(selection, r)
					seen[r.file().Path] = true
				}
			}
			if len(selection) == 0 {
				p.closeImageHistory()
				p.model.focus = "images"
				break
			}
			h.mode = "restore"
			ctx, cancel := context.WithCancel(w.context)
			h.cancel = cancel
			return true, func() tea.Msg {
				defer cancel()
				var files []imageoutput.SavedImage
				var missing bool
				for _, selected := range selection {
					if err := copyHistoryResult(ctx, io.Discard, selected.file()); err != nil {
						if ctx.Err() != nil {
							return historyRestored{h, ctx.Err()}
						}
						missing = true
						continue
					}
					files = append(files, selected.saved())
				}
				// Restoring a gallery uses the saved automatic preview preference.
				// A failed lookup still permits restoring the verified file references.
				mode := "off"
				if group := w.root.Command("images"); group != nil {
					if command := group.Command("generate"); command != nil {
						if preference, err := imageInlineMode(ctx, command, true); err == nil {
							mode = preference
						}
					}
				}
				err := w.restoreSaved(ctx, files, mode)
				if missing && err == nil {
					err = errors.New("saved images changed or missing")
				}
				return historyRestored{h, err}
			}
		case "delete", "backspace":
			h.mode = "remove"
		case "c":
			h.mode = "clear"
		}
	}
	return true, nil
}
func (m *imagePicker) restoreHistoryDraft(e imageHistoryEntry) error {
	if len(e.Files) == 0 {
		return errors.New("This history entry has no saved result.")
	}
	if e.Operation != "generate" && e.Operation != "edit" {
		return errors.New("Studio cannot restore variations. Press E to edit the saved result.")
	}
	setting := func(key, otherwise string) string {
		if value := imageHistoryString(e.Request, key); value != "" && value != "null" {
			return value
		}
		return otherwise
	}
	s := imagePickerSettings{prompt: setting("prompt", ""), model: setting("model", defaultSavedImageModel), size: setting("size", "auto"), quality: setting("quality", "auto"), format: setting("output_format", "png"), count: setting("n", "1"), background: setting("background", "auto"), outputDir: filepath.Dir(e.Files[0].Path)}
	// The parser removes the leading backslash from a literal \@. As with
	// prompts, don't submit a different value when it cannot round-trip.
	for _, value := range []string{s.model, s.size, s.quality, s.format, s.background} {
		if strings.HasPrefix(value, `\@`) {
			return errors.New(`Studio cannot restore a setting beginning with \@. Press E to edit the saved result.`)
		}
	}
	if e.Operation == "edit" {
		if err := s.restoreHistoryEditInputs(e); err != nil {
			return err
		}
	}
	s.restoreStudioOptions(e.Request)
	m.settings = s
	m.draft = []rune(s.prompt)
	m.cursor = len(m.draft)
	m.focusPrompt()
	m.setNote("Restored settings. Review the draft before submitting.", imageSecondary)
	return nil
}

// Restore all inputs before changing the draft. Replaying only part of an edit
// can submit a different request, even when its prompt and settings match.
func (s *imagePickerSettings) restoreHistoryEditInputs(e imageHistoryEntry) error {
	if _, masked := e.Request["mask"]; masked {
		return errors.New("Restore the mask with images history recipe, or press E to edit the saved result.")
	}
	if e.IncompleteRecipe || e.Request["images"] != nil {
		return errors.New("History lacks the original local edit inputs. Press E to edit the saved result.")
	}
	if e.Request["moderation"] != nil || e.Request["style"] != nil {
		return errors.New("Use images history recipe for these edit options, or press E to edit the saved result.")
	}
	var sources []string
	if err := json.Unmarshal(e.Request["image"], &sources); err != nil || len(sources) == 0 || len(sources) > 16 {
		return errors.New("History lacks the original local edit inputs. Press E to edit the saved result.")
	}
	for _, path := range sources {
		if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || verifyImagePickerInput(path, false) != nil {
			return errors.New("An original edit input is unavailable. Press E to edit the saved result.")
		}
	}
	var markup string
	if value, present := e.Request["markup"]; present {
		if json.Unmarshal(value, &markup) != nil || !filepath.IsAbs(markup) || strings.ContainsRune(markup, 0) || verifyImagePickerInput(markup, true) != nil {
			return errors.New("The original markup is unavailable. Press E to edit the saved result.")
		}
	}
	s.editSources, s.editMarkup = strings.Join(sources, "\x00"), markup
	if raw, present := e.Request["input_fidelity"]; present {
		var fidelity string
		if json.Unmarshal(raw, &fidelity) != nil || !slices.Contains(s.fidelityChoices(), fidelity) {
			return errors.New("Use images history recipe for this input fidelity, or press E to edit the saved result.")
		}
	}
	return nil
}
func (m *imagePicker) stageHistoryOutput(path string) error {
	if err := m.setHistoryEditSource(path); err != nil {
		return errors.New("Choose a saved PNG, JPEG, or WebP result that still exists.")
	}
	m.focusPrompt()
	return nil
}
func (w *imagePickerWorkspace) removeSelectedGalleryImage(m *imagePicker) {
	idx := w.selected
	images := w.images
	w.clearHistoryGallery(m)
	for i, entry := range images {
		if i != idx {
			w.appendImage(entry)
		}
	}
	if len(w.images) > 0 {
		w.selected = min(idx, len(w.images)-1)
		m.hasImages = true
		m.focus = "images"
	} else {
		m.focusPrompt()
	}
	m.setNote("Removed from this gallery. The saved file and history are kept.", imageSecondary)
}

func (w *imagePickerWorkspace) clearHistoryGallery(m *imagePicker) {
	if w.previewCancel != nil {
		w.previewCancel()
	}
	w.previewPending = false
	w.previewRevision++
	w.images = nil
	w.nameCounts = nil
	w.selected = 0
	w.offset = 0
	w.expanded = false
	w.expandedRows = nil
	w.expandedNativeRows = 0
	w.expandedIndex = -1
	w.nativeCache = nil
	w.nativeDisplay = nil
	w.nativeFrame = nil
	w.nativeReady = nil
	w.nativeChrome = nil
	w.nativeTransient = nil
	w.nativeBytes = 0
	w.galleryRevision++
	w.galleryJump = true
	m.hasImages = false
}
func (p *imagePickerInline) historyRender() tea.Cmd {
	h := p.workspace.history
	w := p.workspace
	if h.cancel != nil {
		h.cancel()
	}
	ctx, cancel := context.WithCancel(w.context)
	h.cancel = cancel
	h.job++
	job := h.job
	h.mode = "render"
	h.notice = ""
	rows := []imageHistoryRow{h.rows[h.index]}
	if h.pinned != nil && h.pinned.file() != rows[0].file() {
		rows = append([]imageHistoryRow{*h.pinned}, rows...)
	}
	zoom, width, height := h.zoom, p.model.width, p.model.height
	return func() tea.Msg {
		defer cancel()
		lines, err := historyComparison(ctx, w.out, rows, zoom, width, height)
		return historyPreview{h, job, lines, err}
	}
}

type imageHistoryCrop struct {
	image.Image
	bounds image.Rectangle
}

func (c imageHistoryCrop) Bounds() image.Rectangle { return c.bounds }
func historyComparison(ctx context.Context, out *os.File, rows []imageHistoryRow, zoom, width, height int) ([]string, error) {
	cellW, cellH := terminalimage.CellSize(out.Fd())
	columns := max(1, (width-4)/len(rows)-2)
	maxHeight := max(1, height-4)
	var columnsOfRows [][]string
	for _, r := range rows {
		file := r.saved()
		img, err := terminalimage.ReadSavedMatching(ctx, file.Path, file.SHA256)
		if err != nil {
			return nil, err
		}
		bounds := img.Bounds()
		dx, dy := max(1, bounds.Dx()/zoom), max(1, bounds.Dy()/zoom)
		x, y := bounds.Min.X+(bounds.Dx()-dx)/2, bounds.Min.Y+(bounds.Dy()-dy)/2
		// Fit both axes before rendering. Extreme aspect ratios cannot allocate a giant row buffer.
		cols := int(math.Floor(float64(maxHeight*cellH) * float64(dx) / float64(dy) / float64(cellW)))
		if cols < 1 {
			columnsOfRows = append(columnsOfRows, []string{"Preview does not fit."})
			continue
		}
		block, err := terminalimage.PrepareRows(ctx, out, imageHistoryCrop{img, image.Rect(x, y, x+dx, y+dy)}, "blocks", min(columns, cols))
		if err != nil {
			return nil, err
		}
		label := ansi.Truncate(imagePickerLine(filepath.Base(file.Path)), columns, "…")
		columnsOfRows = append(columnsOfRows, append([]string{label}, block...))
	}
	var lines []string
	for i := 0; i <= maxHeight; i++ {
		parts := []string{}
		any := false
		for _, col := range columnsOfRows {
			line := ""
			if i < len(col) {
				line = col[i]
				any = true
			}
			parts = append(parts, line+strings.Repeat(" ", max(0, columns-ansi.StringWidth(line))))
		}
		if !any {
			break
		}
		lines = append(lines, strings.Join(parts, "  "))
	}
	return lines, nil
}
func (h *imageHistoryPanel) view(m *imagePicker) []string {
	width, height := max(1, m.width-4), max(1, m.height)
	var rows []string
	title := "Image history"
	hint := "↑↓ Select · Enter Details · Esc Back"
	switch h.mode {
	case "load":
		rows = []string{"Loading history…"}
	case "restore":
		rows = []string{"Restoring saved results…"}
	case "verify":
		rows = []string{"Verifying saved image…"}
	case "render":
		rows = []string{"Preparing preview…"}
	case "view":
		title = "Image comparison · " + strconv.Itoa(h.zoom) + "×"
		hint = "+ / − Zoom · Esc Back"
		rows = h.preview
	case "clear":
		rows = []string{"Clear this project's saved history? Files stay on disk.", "Y Confirm · Esc Cancel"}
	case "remove":
		rows = []string{"Remove this generation from history? Files stay on disk.", "Y Confirm · Esc Cancel"}
	case "details":
		r := h.rows[h.index]
		e, f := r.entry, r.file()
		title = "Result details"
		hint = "↑↓ Scroll · Esc Back"
		var parts []string
		add := func(label, value string) {
			if value != "" {
				parts = append(parts, label+"  "+imagePickerLine(value))
			}
		}
		add("File", f.Path)
		add("Variant", fmt.Sprintf("%d of %d", r.variant+1, len(e.Files)))
		add("ID", e.ID)
		add("Action", e.Operation)
		add("Prompt", imageHistoryString(e.Request, "prompt"))
		add("Revised prompt", f.RevisedPrompt)
		keys := []string{}
		for k := range e.Request {
			if k != "prompt" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			add(key, imageHistoryString(e.Request, key))
		}
		add("Usage", string(e.Usage))
		add("Recipe", "openai images history recipe "+e.ID)
		for _, part := range parts {
			rows = append(rows, strings.Split(ansi.Hardwrap(part, width, true), "\n")...)
		}
		h.offset = max(0, min(h.offset, len(rows)-max(1, height-3)))
		rows = rows[h.offset:]
	default:
		if len(h.rows) == 0 {
			rows = []string{"No saved image history for this project."}
			if m.hasImages {
				hint = "X Clear gallery · Esc Back"
			}
			break
		}
		title = fmt.Sprintf("Image history · %d results", len(h.rows))
		hint = "↑↓ Select · Enter Details · Esc Back"
		actions := []string{"R Restore settings · E Edit result · G Restore image · A Restore all", "P Pin comparison · V View/compare · X Clear gallery", "Delete Forget generation · C Clear history"}
		available := max(1, height-len(actions)-4)
		h.offset = max(0, max(h.index-available+1, min(h.offset, h.index)))
		for i := h.offset; i < min(len(h.rows), h.offset+available); i++ {
			r := h.rows[i]
			mark := "  "
			if i == h.index {
				mark = "› "
			}
			pin := ""
			if h.pinned != nil && h.pinned.file() == r.file() {
				pin = " [pinned]"
			}
			rows = append(rows, mark+imagePickerLine(filepath.Base(r.file().Path))+pin+"  "+imagePickerLine(imageHistoryString(r.entry.Request, "prompt")))
		}
		rows = append(rows, actions...)
	}
	if h.notice != "" {
		rows = append([]string{imagePickerLine(h.notice)}, rows...)
	}
	lines := []string{"  " + ansi.Truncate(title, width, "…")}
	for _, row := range rows[:min(len(rows), max(0, height-2))] {
		lines = append(lines, "  "+ansi.Truncate(row, width, "…"))
	}
	lines = append(lines, "  "+ansi.Truncate(hint, width, "…"))
	return lines[:min(len(lines), height)]
}
