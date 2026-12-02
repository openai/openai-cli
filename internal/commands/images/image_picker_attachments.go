package images

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
)

const studioMarkupModelNote = "Choose a GPT Image 2.5 or 2.6 model for this annotation, or remove it in Attachments."

func (s imagePickerSettings) unsupportedMarkup() bool {
	return s.editMarkup != "" && !studio25(s.model) && !studio26(s.model)
}

func (s imagePickerSettings) actionLabel() string {
	if s.editSources != "" {
		return "Edit"
	}
	return "Generate"
}

func (s imagePickerSettings) attachments() editAttachments {
	if s.editSources == "" {
		return editAttachments{}
	}
	return editAttachments{sources: strings.Split(s.editSources, "\x00"), markup: s.editMarkup}
}

// Paths can disappear between sessions. Keep the edit draft and let the user
// replace an unavailable input without changing the next action to generation.
func (s imagePickerSettings) validEditDraft() bool {
	if s.editSources == "" {
		return s.editMarkup == ""
	}
	if len(s.editSources)+len(s.editMarkup) > imagePickerStateLimit {
		return false
	}
	if s.editMarkup != "" && (!filepath.IsAbs(s.editMarkup) || strings.ContainsRune(s.editMarkup, 0)) {
		return false
	}
	paths := s.attachments().sources
	if len(paths) > 16 {
		return false
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return false
		}
	}
	return true
}

func verifyImagePickerInput(path string, markup bool) error {
	f, mime, err := openAttachmentImage(path)
	if err != nil {
		return imageSavingFailure("An edit input is unavailable. Open Attachments to replace it.", nil)
	}
	defer f.Close()
	if markup && mime != "image/png" {
		return imageSavingFailure("The markup layer must be a PNG. Open Attachments to replace it.", nil)
	}
	return nil
}

// Stage a saved result through the same path as browser-selected sources.
// Restoring an edit input never starts a request.
func (m *imagePicker) setHistoryEditSource(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	f, _, err := openAttachmentImage(path)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	m.settings.editSources, m.settings.editMarkup = path, ""
	m.noteEditInputs(1)
	return nil
}

type attachmentSession struct {
	cancel context.CancelFunc
	done   chan struct{}
	result editAttachments
	err    error
}

func (m *imagePicker) startAttachmentEditor() tea.Cmd {
	if m.editSession != nil || m.generating {
		return nil
	}
	parent := m.editContext
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	session := &attachmentSession{cancel: cancel, done: make(chan struct{})}
	m.editSession = session
	initial := m.settings.attachments()
	m.setNote("Use the local attachment editor. Esc cancels.", imageSecondary)
	go func() {
		defer close(session.done)
		session.result, session.err = openAttachmentEditor(ctx, initial, cliterminal.OpenBrowser)
	}()
	return func() tea.Msg { <-session.done; return session }
}

func (m *imagePicker) stopAttachmentEditor() {
	if session := m.editSession; session != nil {
		session.cancel()
		<-session.done
		m.editSession = nil
	}
}

func (m *imagePicker) applyAttachmentEditor(session *attachmentSession) {
	if session != m.editSession {
		return
	}
	m.stopAttachmentEditor()
	if session.err != nil {
		if errors.Is(session.err, context.Canceled) {
			m.setNote("Attachment changes discarded.", imageSecondary)
		} else {
			m.setNote("Could not open the local attachment editor. Check browser and local storage access.", imageWarning)
		}
		return
	}
	m.settings.editSources = strings.Join(session.result.sources, "\x00")
	m.settings.editMarkup = session.result.markup
	m.focusPrompt()
	if len(session.result.sources) == 0 {
		m.settings.Fidelity = ""
		m.setNote("No edit inputs. The next request will generate a new image.", imageSecondary)
		return
	}
	m.noteEditInputs(len(session.result.sources))
}

func (m *imagePicker) noteEditInputs(count int) {
	switchedToPNG := m.settings.format == "svg"
	if switchedToPNG {
		m.settings.setStudioFormat("png")
	}
	switch {
	case m.settings.unsupportedMarkup():
		m.setNote(studioMarkupModelNote, imageWarning)
	case switchedToPNG:
		m.setNote("Edit inputs ready. File type changed to PNG for editing.", imageSecondary)
	default:
		m.setNote(fmt.Sprintf("%d edit input(s) ready. Review your prompt before submitting.", count), imageSuccess)
	}
}
