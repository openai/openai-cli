package images

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/term"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/forminput"
	"github.com/openai/openai-cli/internal/readable"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-cli/internal/terminalimage"
	"github.com/openai/openai-go/v3"
)

// imagePickerOptions configures the interactive image settings.
type imagePickerOptions struct {
	editScope     string
	accountModels func() tea.Cmd
	Prompt        string
	// Shell selects quoting for the displayed command, never execution.
	Shell        string
	initial      *imagePickerSettings
	resuming     bool
	initialNote  string
	initialTone  imagePickerTone
	workspace    *imagePickerWorkspace
	generate     func(context.Context, *imagePickerResult) error
	printCommand func(string) error
}

// imagePickerResult contains arguments for the existing images generate command.
// The picker itself never makes API requests or writes image files.
type imagePickerResult struct {
	Args      []string
	Canceled  bool
	PrintOnly bool
	// ExitCode preserves external signal status after terminal cleanup.
	ExitCode   int
	settings   imagePickerSettings
	shell      string
	changed    bool
	draftSaved bool
	workspace  *imagePickerWorkspace
}

func runImagePicker(parent context.Context, input, output *os.File, options imagePickerOptions) (result imagePickerResult, err error) {
	workspaceClosed := false
	defer func() {
		if options.workspace != nil && !workspaceClosed {
			err = errors.Join(err, options.workspace.close())
		}
	}()
	if err := parent.Err(); err != nil {
		return imagePickerResult{}, err
	}
	model, err := newImagePicker(options)
	if err != nil {
		return imagePickerResult{}, err
	}
	model.editContext = parent
	defer model.stopAttachmentEditor()
	initialSettings := model.settings
	model.workspace = options.workspace != nil
	defer model.cancelFolderWork()
	if input == nil || output == nil || !term.IsTerminal(input.Fd()) || !term.IsTerminal(output.Fd()) {
		return imagePickerResult{}, errors.New("the image picker needs terminal input and output")
	}
	if os.Getenv("TERM") == "dumb" {
		return imagePickerResult{}, errors.New("the image picker needs a terminal with cursor support")
	}
	width, height, err := term.GetSize(output.Fd())
	if err != nil {
		return imagePickerResult{}, errors.New("could not read the terminal size")
	}
	model.width, model.height = width, height
	// WithoutRenderer also disables Tea's terminal initialization. Own the input
	// state explicitly and restore it after the painter has closed its modes.
	inputState, err := term.GetState(input.Fd())
	if err != nil {
		return imagePickerResult{}, errors.New("could not read terminal input state")
	}
	outputState, err := term.GetState(output.Fd())
	if err != nil {
		return imagePickerResult{}, errors.New("could not read terminal output state")
	}
	// Intercept signals before raw setup and through terminal restoration.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	// Capture both states before setup: a platform setup can change input and
	// then fail while enabling output. Restore both even after partial failure.
	defer func() {
		err = errors.Join(err, term.Restore(input.Fd(), inputState), term.Restore(output.Fd(), outputState))
	}()
	// Inspect the caller before raw input hides the cooked-shell boundary.
	mouseShell := options.workspace != nil && imagePickerNativeMouseShell(parent, input, output)
	console := uv.NewConsole(input, output, os.Environ())
	_, err = console.MakeRaw()
	if err != nil {
		return imagePickerResult{}, fmt.Errorf("could not enable terminal input: %w", err)
	}
	// Parent cancellation goes through the model so the inline painter clears
	// its final frame before closing. Write failures stop the program at once.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tracked := &imagePickerOutput{File: output, cancel: cancel}
	inline := &imagePickerInline{model: model, output: tracked, profile: cliterminal.ColorProfile(output, os.Environ(), true), resuming: options.resuming}
	inline.iterm = imagePickerUsesITerm(os.Getenv)
	inline.workspace, inline.generate, inline.requestContext = options.workspace, options.generate, parent
	inline.savedSettings = initialSettings
	inline.mouseShell = mouseShell
	programOptions := []tea.ProgramOption{tea.WithInput(input), tea.WithOutput(tracked), tea.WithContext(ctx), tea.WithWindowSize(width, height), tea.WithoutSignalHandler(), tea.WithoutRenderer()}
	model.profile = inline.profile
	model.color = os.Getenv("NO_COLOR") == "" && os.Getenv("FORCE_COLOR") != "0"
	programOptions = append(programOptions, tea.WithColorProfile(inline.profile))
	program := tea.NewProgram(inline, programOptions...)
	if inline.workspace != nil {
		inline.workspace.send = program.Send
		inline.workspace.konsole = interactiveImageEligible(true, true, os.Getenv, runtime.GOOS)
	}
	konsole := inline.workspace != nil && inline.workspace.konsole
	// Route OS signals through the model so cleanup and exit status match
	// keyboard cancellation, without treating a write failure as cancellation.
	listenerDone := make(chan struct{})
	defer func() {
		cancel()
		<-listenerDone
	}()
	go func() {
		defer close(listenerDone)
		// Tea's resize handler is inactive without its renderer. Polling also
		// catches resizes on terminals that do not deliver SIGWINCH.
		resize := time.NewTicker(100 * time.Millisecond)
		defer resize.Stop()
		cellWidth, cellHeight := 0, 0
		if konsole {
			cellWidth, cellHeight = terminalimage.CellSize(output.Fd())
		}
		for {
			select {
			case received := <-signals:
				// Keep signal interception until terminal-safe cleanup completes.
				// A second signal must not interrupt mouse or input restoration.
				code := 130
				if received == syscall.SIGTERM {
					code = 143
				} else if received == syscall.SIGHUP {
					code = 129
				}
				program.Send(imagePickerStopMsg{code: code})
				return
			case <-ctx.Done():
				return
			case <-parent.Done():
				program.Send(imagePickerStopMsg{code: 130})
				return
			case <-resize.C:
				w, h, err := term.GetSize(output.Fd())
				if err != nil {
					program.Send(imagePickerSizeErrorMsg{})
					return
				}
				cw, ch := cellWidth, cellHeight
				if konsole {
					cw, ch = terminalimage.CellSize(output.Fd())
				}
				if w != width || h != height || cw != cellWidth || ch != cellHeight {
					width, height = w, h
					cellWidth, cellHeight = cw, ch
					program.Send(tea.WindowSizeMsg{Width: w, Height: h})
				}
			}
		}
	}()
	_, runErr := program.Run()
	if inline.workspace != nil {
		inline.err = errors.Join(inline.err, inline.workspace.stopMouse())
	}
	inline.stopWorkspaceRequest()
	if inline.workspace != nil {
		// DECRC also restores wrapping. Finish every workspace cursor restore
		// before the inline mode owner restores the caller's wrapping mode.
		workspaceClosed = true
		inline.err = errors.Join(inline.err, inline.workspace.close())
	}
	inline.close()
	writeErr := tracked.Err()
	if (writeErr != nil || inline.err != nil) && errors.Is(runErr, context.Canceled) {
		// Rendering failures stop Tea through its private context. Keep their
		// actual cause; real caller cancellation is joined separately below.
		runErr = nil
	}
	if writeErr != nil {
		writeErr = imagePickerDisplayFailure(writeErr)
	}
	if inline.workspace != nil {
		initialSettings = inline.savedSettings
		if inline.selection != nil && inline.selection.draftSaved {
			initialSettings = inline.selection.settings
		}
	}
	result = model.snapshotResult(initialSettings)
	result.workspace = inline.workspace
	err = errors.Join(runErr, writeErr, inline.err, parent.Err())
	return result, err
}

func imagePickerDisplayFailure(cause error) error {
	if cause == nil {
		return nil
	}
	// Display deadlines describe local output, not an uncertain API request.
	return &localcommands.LocalError{Message: "Could not display the image picker. Saved images remain available.", Cause: cause}
}

// Capture the live draft even when cancellation intentionally discards Args.
func (m *imagePicker) snapshotResult(initial imagePickerSettings) imagePickerResult {
	result := m.result
	result.settings = m.settings
	result.changed = m.settings != initial
	return result
}

type imagePickerStopMsg struct{ code int }

// Stop on the first failed terminal write and retain that failure while the
// input loop exits and the painter attempts terminal cleanup.
type imagePickerOutput struct {
	*os.File
	mu     sync.Mutex
	err    error
	cancel context.CancelFunc
}

// io.WriteString must use the same error tracking as Write, rather than the
// embedded file's method, so failed repaints stop the input loop too.
func (w *imagePickerOutput) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *imagePickerOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.File.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if w.err == nil && err != nil {
		w.err = err
		w.cancel()
	}
	return n, err
}

func (w *imagePickerOutput) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

type imagePickerSettings struct {
	editScope string
	imageStudioOptions
	editSources, editMarkup                                            string // NUL separates paths without a filename encoding assumption.
	prompt, model, size, quality, background, format, count, outputDir string
}

type imagePicker struct {
	accountModels     func() tea.Cmd
	accountPending    bool
	accountIDs        []string
	editContext       context.Context
	editSession       *attachmentSession
	settings          imagePickerSettings
	settingInput      forminput.Editor
	linkedSize        string
	page, field       string
	shell             string
	focus             string
	studioAction      int
	studioEditorFocus string
	returnPage        string
	returnSelected    int
	draft             []rune
	cursor            int
	selected          int
	commandOffset     int
	optionOffset      int
	optionPage        string
	optionField       string
	width, height     int
	color             bool
	dark              bool
	profile           colorprofile.Profile
	note              string
	noteTone          imagePickerTone
	workspace         bool
	hasImages         bool
	generating        bool
	result            imagePickerResult
	folder            imagePickerFolder
}

type imagePickerRow struct {
	id, label, value, detail string
}

func newImagePicker(options imagePickerOptions) (*imagePicker, error) {
	m := &imagePicker{
		accountModels: options.accountModels,
		settings:      imagePickerSettings{prompt: options.Prompt, model: defaultSavedImageModel, size: "1024x1024", quality: "auto", background: "auto", format: "png", count: "1"},
		page:          "settings", focus: "prompt", color: true, dark: cliterminal.DarkBackground(os.Getenv("COLORFGBG")), profile: colorprofile.TrueColor,
		draft: []rune(options.Prompt), cursor: len([]rune(options.Prompt)),
	}
	if options.initial != nil {
		m.settings = *options.initial
		// Session restoration supplies Prompt explicitly. Direct callers can
		// still override the restored description, including clearing it.
		m.settings.prompt = options.Prompt
	}
	m.shell = options.Shell
	m.setNote(options.initialNote, options.initialTone)
	return m, nil
}

func (m *imagePicker) Init() tea.Cmd {
	// The inline wrapper owns terminal initialization.
	return nil
}

func (m *imagePicker) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if m.result.Canceled {
		return m, nil
	}
	// Cancellation can still stop a submitted action before the picker exits.
	switch msg := message.(type) {
	case imagePickerStopMsg:
		m.cancelFolderWork()
		m.result = imagePickerResult{Canceled: true, ExitCode: msg.code}
		return m, tea.Quit
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			m.cancelFolderWork()
			m.result = imagePickerResult{Canceled: true}
			return m, tea.Quit
		}
	}
	if session, ok := message.(*attachmentSession); ok {
		m.applyAttachmentEditor(session)
		return m, nil
	}
	if m.editSession != nil {
		switch event := message.(type) {
		case tea.KeyPressMsg:
			if event.String() == "esc" {
				m.editSession.cancel()
			}
		case tea.WindowSizeMsg:
			m.width, m.height = event.Width, event.Height
			m.clampCommandOffset()
		}
		return m, nil
	}
	// Ignore queued keys and paste after submission; run the captured command once.
	if len(m.result.Args) != 0 {
		return m, nil
	}
	switch msg := message.(type) {
	case imageAccountModelsMsg:
		m.accountPending = false
		if msg.err != nil {
			m.setNote("Could not load account models. Use the offline choices or an exact ID.", imageWarning)
		} else {
			m.accountIDs = msg.ids
			if m.page == "choose" && m.field == "model" {
				m.selectCurrent("model")
			}
			m.setNote(fmt.Sprintf("%d visible image model IDs. Generation access can differ.", len(msg.ids)), imageSecondary)
		}
		return m, nil
	case imagePickerFolderMsg:
		return m, m.finishFolderWork(msg)
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clampCommandOffset()
	case tea.PasteMsg:
		if m.folder.busy == "submit" || m.folder.busy == "select" {
			return m, nil
		}
		if m.focus == "setting" {
			m.insertSetting(msg.Content)
		} else if m.focus == "path" {
			m.insertFolderPath(msg.Content)
		} else if m.focus == "prompt" {
			m.insertPrompt(msg.Content)
		} else {
			m.setNote("Return to Prompt to paste text.", imageWarning)
		}
	case tea.KeyPressMsg:
		key := msg.String()
		if m.focus == "setting" {
			m.editSetting(msg)
			return m, nil
		}
		if key == "esc" {
			if m.page == "folder" || m.page == "path" || m.folder.busy == "submit" {
				return m, m.backFolder()
			}
			m.focusPrompt()
			return m, nil
		}
		if m.folder.busy == "submit" || m.folder.busy == "select" {
			return m, nil
		}
		if m.focus == "path" {
			if m.width >= 40 && m.height >= 12 {
				return m, m.editFolderPath(msg)
			}
			return m, nil
		}
		// Esc immediately followed by another key can arrive as an Alt key.
		// Leave menus first; no Alt shortcuts are assigned
		// there. In the prompt itself, Alt+Enter still inserts a newline.
		if msg.Mod&tea.ModAlt != 0 {
			printable := (msg.Mod == tea.ModAlt || msg.Mod == tea.ModAlt|tea.ModShift) && unicode.IsPrint(msg.Code)
			if m.focus != "prompt" || printable {
				m.focusPrompt()
				if printable {
					letter := msg.Code
					if msg.Mod&tea.ModShift != 0 {
						letter = unicode.ToUpper(letter)
					}
					m.insertPrompt(string(letter))
				}
				return m, nil
			}
		}
		if key == "q" && m.focus != "prompt" {
			m.cancelFolderWork()
			m.result = imagePickerResult{Canceled: true}
			return m, tea.Quit
		}
		// At very small sizes, only returning to the prompt or quitting is safe.
		if m.width < 40 || m.height < 12 {
			return m, nil
		}
		if g, wide := imageStudioLayout(m.width, m.height); m.workspace && wide {
			if handled, cmd := m.studioKey(key, g); handled {
				return m, cmd
			}
		}
		switch key {
		case "f4":
			if m.workspace {
				return m, m.startAttachmentEditor()
			}
		case "ctrl+g":
			return m, m.activate(imagePickerRow{id: "generate"})
		case "ctrl+p":
			return m, m.activate(imagePickerRow{id: "print"})
		case "tab", "shift+tab":
			m.cycleFocus(key == "shift+tab")
			return m, nil
		}
		if m.focus == "prompt" {
			switch key {
			case "enter":
				return m, m.activate(imagePickerRow{id: "generate"})
			case "down":
				m.focus, m.selected = "options", 0
			default:
				m.editPrompt(msg)
			}
			return m, nil
		}
		if m.focus == "command" {
			if key == "up" && m.commandOffset == 0 {
				m.focus, m.selected = "options", len(m.rows())-1
				return m, nil
			}
			if m.scrollCommand(key) {
				return m, nil
			}
			switch key {
			case "enter":
				return m, m.activate(imagePickerRow{id: "generate"})
			}
			return m, nil
		}
		rows := m.rows()
		switch key {
		case "up":
			if m.selected == 0 {
				m.focus = "prompt"
			} else {
				m.selected--
			}
		case "down":
			if m.selected == len(rows)-1 {
				m.focus, m.commandOffset = "command", 0
			} else {
				m.selected++
			}
		case "home":
			m.selected = 0
		case "end":
			m.selected = len(rows) - 1
		case "left":
			return m, m.back()
		case "enter":
			return m, m.activate(rows[m.selected])
		}
	}
	return m, nil
}

// Esc closes any menu without applying its highlighted choice. Committed
// settings and prompt text remain intact.
func (m *imagePicker) focusPrompt() {
	m.cancelFolderWork()
	m.page, m.focus, m.selected, m.note = "settings", "prompt", 0, ""
}

func (m *imagePicker) rows() []imagePickerRow {
	s := m.settings
	switch m.page {
	case "folder":
		return m.folderRows()
	case "path":
		return m.folderCompletionRows()
	case "choose":
		return m.choices(m.field)
	case "more":
		return m.studioOptionRows()
	case "dimensions":
		return m.dimensionRows()
	case "input":
		return m.inputRows()
	}
	rows := []imagePickerRow{
		{id: "model", label: "Model", value: s.model},
		{id: "size", label: "Size / aspect", value: imagePickerSizeLabel(s.size)},
		{id: "quality", label: "Quality", value: readable.ChoiceTitle(s.quality)},
		{id: "count", label: "Images", value: s.count},
		{id: "background", label: "Background", value: readable.ChoiceTitle(s.background)},
	}
	return append(rows, m.folderRow(), imagePickerRow{id: "more", label: "More options", value: strings.ToUpper(s.format)})
}

func (m *imagePicker) cycleFocus(backwards bool) {
	sections := []string{"prompt", "options", "command"}
	if m.workspace && m.hasImages {
		sections = append(sections, "images")
	}
	m.focus, _ = forminput.Cycle(sections, m.focus, backwards)
}

func supportsExtendedQuality(model string) bool {
	switch model {
	case openai.ImageModelGPTImage2_6Sunburst, openai.ImageModelGPTImage2_6Flare,
		openai.ImageModelGPTImage2_5Sunburst, openai.ImageModelGPTImage2_5Flare:
		return true
	}
	return false
}

func (m *imagePicker) choices(field string) []imagePickerRow {
	var values []string
	switch field {
	case "model":
		values = []string{
			openai.ImageModelGPTImage2_6Sunburst, openai.ImageModelGPTImage2_6Flare,
			openai.ImageModelGPTImage2_5Sunburst, openai.ImageModelGPTImage2_5Flare,
			openai.ImageModelGPTImage2, openai.ImageModelGPTImage1_5, openai.ImageModelGPTImage1Mini,
		}
		if m.accountIDs != nil {
			values = m.accountIDs
		}
	case "size":
		values = m.settings.sizeChoices()
	case "quality":
		values = []string{"auto", "low", "medium", "high"}
		if supportsExtendedQuality(m.settings.model) {
			values = append(values, "xhigh", "max")
		}
	case "background":
		values = []string{"auto", "opaque", "transparent"}
	case "format":
		values = []string{"png", "jpeg", "webp"}
		if studio26(m.settings.model) {
			if m.settings.editSources == "" {
				values = append(values, "svg")
			}
			values = append(values, "gif")
		}
	case "count":
		limit := 10
		if m.settings.format == "svg" {
			limit = 1
		}
		for n := 1; n <= limit; n++ {
			values = append(values, fmt.Sprint(n))
		}
	default:
		return m.studioChoices(field)
	}
	rows := make([]imagePickerRow, 0, len(values))
	for _, value := range values {
		row := imagePickerRow{id: "choice", value: value, label: readable.ChoiceTitle(value)}
		switch field {
		case "model":
			row.label = value
			if value == defaultSavedImageModel {
				row.detail = "CLI default"
			}
		case "size":
			row.label = imagePickerSizeLabel(value)
		case "format":
			row.label = strings.ToUpper(value)
			if value == "jpeg" {
				row.detail = "No transparency"
			}
		}
		if value == "auto" {
			row.label = fmt.Sprintf("%-10s %s", row.label, "Model chooses")
		}
		rows = append(rows, row)
	}
	if field == "size" && m.settings.customDimensions() {
		rows = append(rows, imagePickerRow{id: "dimensions", label: "Custom dimensions…"})
	}
	if field == "model" {
		if m.accountModels != nil {
			label := "Load account models…"
			if m.accountPending {
				label = "Loading account models…"
			}
			rows = append(rows, imagePickerRow{id: "account-models", label: label})
			if m.accountIDs != nil {
				rows = append(rows, imagePickerRow{id: "offline-models", label: "Use offline catalog"})
			}
		}
		rows = append(rows, imagePickerRow{id: "exact-model", label: "Enter exact model ID…"})
	}
	return rows
}

func (m *imagePicker) value(field string) string {
	s := m.settings
	switch field {
	case "model":
		return s.model
	case "size":
		return s.size
	case "quality":
		return s.quality
	case "background":
		return s.background
	case "format":
		return s.format
	case "count":
		return s.count
	}
	return m.studioOptionValue(field)
}

func (m *imagePicker) choose(field string) {
	m.page, m.field = "choose", field
	m.selectCurrent(field)
}

func (m *imagePicker) apply(value string) {
	if m.value(m.field) != value {
		m.commandOffset = 0
	}
	m.setNote("", imageSecondary)
	s := &m.settings
	switch m.field {
	case "model":
		s.model = value
		s.normalizeStudioModel()
		if (s.quality == "xhigh" || s.quality == "max") && !supportsExtendedQuality(value) {
			s.quality = "auto"
			m.setNote("Quality changed to Auto for this model.", imageWarning)
		}
	case "size":
		s.size = value
		m.linkedSize = ""
	case "quality":
		s.quality = value
	case "background":
		s.background = value
		if value == "transparent" && s.format == "jpeg" {
			s.setStudioFormat("png")
			m.setNote("File type changed to PNG to keep transparency.", imageWarning)
		}
	case "format":
		s.setStudioFormat(value)
		m.linkedSize = ""
		if value == "jpeg" && s.background == "transparent" {
			s.background = "opaque"
			m.setNote("Background changed to Opaque for JPEG.", imageWarning)
		}
	case "count":
		s.count = value
		if value != "1" {
			s.Partials = ""
		}
	default:
		m.applyStudioOption(value)
	}
}

func (m *imagePicker) activate(row imagePickerRow) tea.Cmd {
	switch row.id {
	case "attachments":
		return m.startAttachmentEditor()
	case "folder", "folder-default", "folder-current", "folder-path", "folder-back":
		return m.activateFolder(row.id)
	case "choice":
		if m.field == "template" {
			m.applyTemplate(row.value)
			return nil
		}
		m.apply(row.value)
		m.page, m.selected = m.returnPage, m.returnSelected
	case "account-models":
		if m.accountModels != nil && !m.accountPending {
			m.accountPending = true
			return m.accountModels()
		}
	case "offline-models":
		m.accountIDs = nil
		m.selectCurrent("model")
	case "dimensions":
		m.page, m.selected = "dimensions", 0
	case "link-size":
		if m.linkedSize == "" {
			m.linkedSize = m.settings.editableSize()
		} else {
			m.linkedSize = ""
		}
	case "width", "height", "exact-model", "svg-model", "duration", "compression":
		m.beginSetting(row.id)
	case "model", "size", "quality", "background", "format", "count", "complexity", "template", "svg-effort", "frames", "moderation", "partials", "fidelity":
		m.returnPage, m.returnSelected = m.page, m.selected
		m.choose(row.id)

	case "more":
		m.page, m.selected = "more", 0
	case "generate", "print":
		if row.id == "print" && cliterminal.ShellQuoter(m.shell) == nil {
			m.setNote(imagePickerUnsupportedShell, imageWarning)
			return nil
		}
		if m.validPrompt() {
			return m.submitWithFolder(row.id == "print")
		}
	case "back":
		return m.back()
	}
	return nil
}

func (m *imagePicker) selectCurrent(field string) {
	m.selected = 0
	for i, row := range m.choices(field) {
		if row.value == m.value(field) {
			m.selected = i
		}
	}
}

func (m *imagePicker) validPrompt() bool {
	switch {
	case m.settings.unsupportedMarkup():
		m.setNote(studioMarkupModelNote, imageWarning)
	case !m.settings.validStudioSize():
		m.setNote("Adjust custom dimensions to the model’s size limits.", imageWarning)
	case strings.TrimSpace(m.settings.prompt) == "":
		m.setNote("Add a prompt first.", imageWarning)
	case strings.ContainsRune(m.settings.prompt, 0):
		m.setNote("Remove the NUL character; shell arguments cannot contain it.", imageWarning)
	case strings.HasPrefix(m.settings.prompt, `\@`):
		m.setNote(`Prompts beginning with \@ cannot be represented by the request parser.`, imageWarning)
	default:
		return true
	}
	return false
}

func (m *imagePicker) back() tea.Cmd {
	m.setNote("", imageSecondary)
	switch m.page {
	case "folder", "path":
		return m.backFolder()
	case "more":
		m.page = "settings"
		m.selected = len(m.rows()) - 1
	case "dimensions":
		m.choose("size")
	case "choose":
		m.page, m.selected = m.returnPage, m.returnSelected
	default:
		m.focus = "prompt"
	}
	return nil
}

func (m *imagePicker) insertPrompt(text string) {
	editor := forminput.Editor{Text: m.draft, Cursor: m.cursor}
	editor.Insert(text)
	m.draft, m.cursor = editor.Text, editor.Cursor
	m.settings.prompt = string(m.draft)
	if text != "" {
		m.commandOffset = 0
	}
	m.setNote("", imageSecondary)
}

func (m *imagePicker) editPrompt(key tea.KeyPressMsg) {
	previous := m.settings.prompt
	editor := forminput.Editor{Text: m.draft, Cursor: m.cursor}
	switch key.String() {
	case "left":
		editor.Move(-1)
	case "right":
		editor.Move(1)
	case "home", "ctrl+a":
		editor.Cursor = 0
	case "end", "ctrl+e":
		editor.Cursor = len(editor.Text)
	case "ctrl+u":
		editor.DeleteBefore()
	case "backspace":
		editor.Backspace()
	case "delete":
		editor.Delete()
	case "alt+enter":
		m.insertPrompt("\n")
		return
	default:
		if key.Text != "" {
			m.insertPrompt(key.Text)
			return
		}
	}
	m.draft, m.cursor = editor.Text, editor.Cursor
	m.settings.prompt = string(m.draft)
	if m.settings.prompt != previous {
		m.commandOffset = 0
		m.setNote("", imageSecondary)
	}
}
