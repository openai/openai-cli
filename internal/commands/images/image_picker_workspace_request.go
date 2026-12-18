package images

import (
	"context"
	"errors"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	clioutput "github.com/openai/openai-cli/internal/output"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
)

const imagePickerRequestFailureNote = "Couldn't create your image."

func (w *imagePickerWorkspace) addDetail(text string, tone imagePickerTone) {
	w.diagnostics = append(w.diagnostics, imagePickerDiagnostic{details: []imagePickerDetail{{text: text, tone: tone}}})
}

func (p *imagePickerInline) startWorkspaceRequest() tea.Cmd {
	result := p.model.result
	result.settings, result.workspace = p.model.settings, p.workspace
	p.selection = &result
	p.model.result = imagePickerResult{}
	p.model.generating, p.busy = true, true
	p.model.setNote("", imageSecondary)
	p.workspace.clearRequestDiagnostics()
	p.workspace.requestFirstImage = len(p.workspace.images)
	p.workspace.animationFrame = 0
	p.workspace.fontNotice = false
	p.workspace.stage, p.workspace.since = clioutput.LoadingWaiting, time.Now()
	ctx, cancel := context.WithCancel(p.requestContext)
	ctx = context.WithValue(ctx, imagePickerWorkspaceKey{}, p.workspace)
	ctx = context.WithValue(ctx, imagePickerLoadingPromptKey{}, result.settings.prompt)
	p.requestCancel, p.requestDone = cancel, make(chan struct{})
	p.requestErr = nil
	done := p.requestDone
	p.draw()
	if p.err != nil {
		cancel()
		p.requestErr = p.err
		close(done)
		return tea.Quit
	}
	go func() {
		err := p.generate(ctx, &result)
		if err != nil && imagePickerRecoverableRequest(err) && !cliterminal.IsWriterTerminal(os.Stderr) {
			if displayErr := writeImagePickerRequestMessage(ctx, imagePickerDiagnostics(ctx), err, result.draftSaved); displayErr != nil {
				err = errors.Join(err, displayErr)
			}
		}
		p.requestErr = err
		close(done)
		p.workspace.send(imagePickerWorkspaceDone{err, result.draftSaved})
	}()
	return imagePickerWorkspaceClock(p.workspace.since)
}

func (p *imagePickerInline) updateWorkspace(msg tea.Msg) (bool, tea.Cmd) {
	draw := func(header bool) {
		if err := p.workspace.draw(p.model, p.profile, p.busy, header); err != nil {
			p.err = err
			p.output.cancel()
			return
		}
		if p.err == nil {
			p.prepareExpanded()
		}
	}
	// The browser editor owns the current draft until it returns. Let the
	// picker handle keyboard cancellation; suppress gallery input while editing.
	if p.model != nil && p.model.editSession != nil {
		switch msg.(type) {
		case tea.KeyPressMsg, tea.PasteMsg:
			return false, nil
		case tea.MouseWheelMsg, tea.MouseClickMsg, tea.MouseReleaseMsg:
			return true, nil
		}
	}
	if ok, cmd := p.historyMessages(msg); ok {
		draw(true)
		return true, cmd
	}
	if p.workspace.history != nil {
		switch msg.(type) {
		case tea.MouseWheelMsg, tea.MouseClickMsg, tea.MouseReleaseMsg, tea.PasteMsg:
			return true, nil
		}
	}
	switch msg := msg.(type) {
	case tmuxClientCheck:
		if p.workspace.changedTmuxClient(msg) {
			draw(false)
		}
		return true, p.workspace.watchTmuxClient()
	case imagePickerNativeWritten:
		if err := p.workspace.finishNativeTransfer(msg.transfer); err != nil {
			p.err = errors.Join(p.err, imagePickerDisplayFailure(err))
			p.output.cancel()
			return true, tea.Quit
		}
		if p.err != nil || p.model.result.Canceled {
			return true, tea.Quit
		}
		if p.workspace.context == nil || p.workspace.context.Err() == nil {
			draw(true)
		}
		return true, p.workspace.watchTmuxClient()
	case imagePickerPreviewFailure:
		p.err = errors.Join(p.err, msg.err)
		p.output.cancel()
		return true, tea.Quit
	case imagePickerOpened:
		p.workspace.opening = false
		p.workspace.openCancel = nil
		p.workspace.openError = msg.err != nil
		p.workspace.openErrorIndex = msg.index
		draw(false)
		return true, nil
	case tea.ModeReportMsg:
		if p.workspace.mouse.report(msg) {
			if p.started {
				draw(false)
			}
			return true, nil
		}
		return false, nil
	case tea.CursorPositionMsg:
		w := p.workspace
		if w.originQueryPending {
			w.originQueryPending = false
			if w.originQueryRevision == w.frameRevision {
				w.origin = msg.Y
				w.originKnown = msg.Y >= 0 && msg.Y+len(w.painted) <= w.height
			}
			draw(false)
		}
		return true, nil
	case imagePickerWorkspaceTick:
		if p.busy && msg.started.Equal(p.workspace.since) {
			p.workspace.animationFrame++
			draw(false)
			return true, imagePickerWorkspaceClock(msg.started)
		}
		return true, nil
	case imagePickerWorkspaceStage:
		p.workspace.stage = clioutput.LoadingStage(msg)
		draw(false)
		return true, nil
	case imagePickerWorkspaceRows:
		for _, row := range msg.rows {
			p.workspace.addDetail(row, imageWarning)
		}
		draw(false)
		return true, nil
	case imagePickerWorkspaceImage:
		w := p.workspace
		follow := len(w.images) == 0 || (p.model.focus != "images" && !w.expanded && w.offset >= max(0, len(w.displayRows)-w.viewportRows))
		if _, wide := imageStudioLayout(p.model.width, p.model.height); wide {
			// Open the first result of this request. Leave later results to the arrows.
			follow = len(w.images) == w.requestFirstImage && p.model.focus != "images" && !w.expanded
		}
		w.appendImage(msg)
		p.model.hasImages = true
		if follow {
			w.selected = len(w.images) - 1
			w.galleryJump = true
		}
		if msg.regionBounds.Empty() {
			w.stageNativeRows(len(w.images)-1, false, msg.columns, msg.rows)
		}
		draw(true)
		return true, nil
	case imagePickerExpandedRows:
		w := p.workspace
		if msg.revision == w.previewRevision {
			w.previewPending = false
		}
		geometryCurrent := msg.size == w.previewSize && (msg.size.width == 0 || p.model != nil && msg.size.width == p.model.width && msg.size.height == p.model.height)
		if msg.revision == w.previewRevision && geometryCurrent && msg.index >= 0 && msg.index < len(w.images) && (msg.inline || msg.index == w.selected) {
			w.previewPending = false
			if msg.placement.region.rows > 0 {
				if len(msg.rows) == 1 {
					w.nativeTransient = map[imagePickerNativeRow]string{msg.placement: msg.rows[0]}
				} else {
					w.invalidateRegionImage(msg.index)
				}
				draw(false)
				return true, nil
			}
			if msg.inline {
				w.replaceImageRows(msg)
				w.stageNativeRows(msg.index, false, msg.columns, msg.rows)
				draw(false)

				return true, nil
			}
			w.expandedIndex, w.expandedSize, w.expandedRows = msg.index, msg.size, msg.rows
			w.expandedNativeRows, w.expandedColumns = 0, msg.columns
			if imagePickerNativeRows(msg.rows) {
				w.expandedNativeRows, w.expandedRows = len(msg.rows), nil
			}
			w.discardNativeGeometry(msg.index, true, msg.columns, w.expandedNativeRows)
			if msg.protocol != "" && !w.konsole {
				w.images[msg.index].protocol = msg.protocol
			}
			if w.expanded {
				w.stageNativeRows(msg.index, true, msg.columns, msg.rows)
				draw(false)
			}
		}
		return true, nil
	case imagePickerWorkspaceDone:
		p.requestCancel()
		p.requestCancel = nil
		p.model.generating, p.busy = false, false
		if msg.draftSaved {
			p.savedSettings = p.model.settings
		}
		p.selection = nil
		if p.model.result.Canceled && imagePickerSafePreviewFailure(msg.err) {
			return true, tea.Quit
		}
		p.submitAfter = time.Now().Add(imagePickerResumeQuiet)
		if msg.err != nil {
			if !imagePickerRecoverableRequest(msg.err) {
				p.err = errors.Join(p.err, msg.err)
				return true, tea.Quit
			}
			p.workspace.diagnostics = append(p.workspace.diagnostics, imagePickerRequestDiagnostic(msg.err, msg.draftSaved))
			p.workspace.offset = 0
			p.workspace.galleryDetails = true
			p.model.setNote(imagePickerRequestFailureNote, imageFailure)
		} else {
			p.model.setNote("All images saved.", imageSuccess)
		}
		draw(true)
		return true, nil
	case imagePickerStopMsg:
		if p.workspace.previewCancel != nil {
			p.workspace.previewCancel()
		}
		if p.requestCancel != nil {
			p.requestCancel()
		}
	case tea.MouseWheelMsg:
		if p.galleryWheel(msg) {
			draw(false)
		}
		return true, nil
	case tea.MouseClickMsg:
		if p.studioClick(msg) {
			draw(true)
		}
		return true, nil
	case tea.MouseReleaseMsg:
		return true, nil
	case tea.KeyPressMsg:
		if ok, cmd := p.historyKey(msg.String()); ok {
			draw(true)
			return true, cmd
		}
		if !p.workspace.expanded {
			switch msg.String() {
			case "esc", "tab", "shift+tab", "left", "right", "up", "down", "home", "end", "pgup", "pgdown":
				p.workspace.viewAfter = time.Time{}
			}
		}
		if msg.String() == "ctrl+c" {
			if p.workspace.previewCancel != nil {
				p.workspace.previewCancel()
			}
			if p.requestCancel != nil {
				p.requestCancel()
			}
			return false, nil
		}
		if (msg.String() == "o" || msg.String() == "O") && (p.workspace.expanded || p.model.focus == "images") {
			p.openSelectedImage()
			return true, nil
		}
		if p.workspace.expanded {
			w := p.workspace
			switch msg.String() {
			case "esc", "q", "backspace":
				p.closeExpanded()
			case "left", "right":
				delta := 1
				if msg.String() == "left" {
					delta = -1
				}
				w.selectImage(delta)

			case "up", "down", "pgup", "pgdown", "home", "end":
				delta := 1
				if msg.String() == "pgup" || msg.String() == "pgdown" {
					delta = max(1, p.model.height-4)
				}
				if msg.String() == "up" || msg.String() == "pgup" {
					delta = -delta
				}
				if msg.String() == "home" {
					w.images[w.selected].offset = 0
				} else if msg.String() == "end" {
					w.scrollExpanded(int(^uint(0) >> 1))
				} else {
					w.scrollExpanded(delta)
				}
			}
			draw(false)
			return true, nil
		}
		if p.busy && (msg.String() == "tab" || msg.String() == "shift+tab") {
			if _, wide := imageStudioLayout(p.model.width, p.model.height); wide && !p.model.galleryModal() {
				p.model.studioSwitchPane()
				draw(true)
				return true, nil
			}
		}
		if p.busy && len(p.workspace.images) > 0 && (msg.String() == "tab" || msg.String() == "shift+tab") {
			if p.model.focus == "images" {
				p.model.focus = "prompt"
			} else {
				p.model.focus = "images"
			}
			draw(true)
			return true, nil
		}
		if p.model.focus == "images" {
			switch msg.String() {
			case "enter":
				now := time.Now()
				if now.Before(p.workspace.viewAfter) {
					p.workspace.viewAfter = now.Add(imagePickerResumeQuiet)
					return true, nil
				}
				p.expandImages()
			case "up":
				p.workspace.scroll(-1)
			case "down":
				p.workspace.scroll(1)
			case "left":
				p.workspace.selectImage(-1)

			case "right":
				p.workspace.selectImage(1)

			case "home":
				p.workspace.selectImage(-len(p.workspace.images))
			case "end":
				p.workspace.selectImage(len(p.workspace.images))
			case "esc":
				p.model.focus = "prompt"
			default:
				break
			}
			if msg.String() == "enter" || msg.String() == "left" || msg.String() == "right" || msg.String() == "up" || msg.String() == "down" || msg.String() == "home" || msg.String() == "end" || msg.String() == "esc" {

				draw(true)
				return true, nil
			}
		}
		if (p.busy || p.model.focus != "command") && (msg.String() == "pgup" || msg.String() == "pgdown") {
			delta := max(1, p.workspace.viewportRows)
			if msg.String() == "pgup" {
				delta = -delta
			}
			p.workspace.scroll(delta)

			draw(false)
			return true, nil
		}
		if p.busy {
			return true, nil
		}
	case tea.PasteMsg:
		if p.busy || p.workspace.expanded {
			return true, nil
		}
	}
	return false, nil
}
