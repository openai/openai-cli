package commandsuggest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/terminal"
)

// ErrCanceled means that the picker returned no selection.
var ErrCanceled = errors.New("command selection canceled")

type commandPicker struct {
	candidates      []Candidate
	workflows       []int
	allCommands     bool
	search          *searchIndex
	matches         []int
	query           []rune
	cursor          int
	selected        int
	width, height   int
	readWindowSize  func() (int, int, error)
	result          Candidate
	done            bool
	title           string
	enterAction     EnterAction
	setupPrompt     string
	confirmSetup    bool
	enableInsertion bool
	dark, color     bool
	backgroundKnown bool
	fullScreen      bool
}

func newCommandPicker(candidates []Candidate, title string, enterAction EnterAction) *commandPicker {
	m := &commandPicker{candidates: candidates, search: newSearchIndex(candidates), title: title, enterAction: enterAction, dark: true}
	for i, candidate := range candidates {
		if candidate.Workflow != nil {
			m.workflows = append(m.workflows, i)
		}
	}
	slices.SortFunc(m.workflows, func(a, b int) int {
		return cmp.Compare(candidates[a].Workflow.Order, candidates[b].Workflow.Order)
	})
	m.filter()
	return m
}

type pollPickerSize struct{}

func nextPickerSize() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return pollPickerSize{} })
}

func (m *commandPicker) Init() tea.Cmd {
	var background, resize tea.Cmd
	if m.color {
		background = tea.RequestBackgroundColor
	}
	if m.readWindowSize != nil {
		resize = nextPickerSize()
	}
	return tea.Batch(background, resize)
}

// Check whether the displayed dimensions still match the output terminal.
// Send changes through Bubble Tea so its renderer also resizes.
func (m *commandPicker) checkWindowSize() (resize tea.Cmd, ready bool) {
	if m.readWindowSize == nil {
		return nil, true
	}
	width, height, err := m.readWindowSize()
	if err != nil || width <= 0 || height <= 0 {
		return nil, false
	}
	if width == m.width && height == m.height {
		return nil, true
	}
	return func() tea.Msg { return tea.WindowSizeMsg{Width: width, Height: height} }, false
}

func (m *commandPicker) showingWorkflows() bool {
	return len(m.workflows) != 0 && !m.allCommands && len(m.query) == 0
}

func (m *commandPicker) filter() {
	if m.showingWorkflows() {
		m.matches = m.workflows
	} else {
		m.matches = m.search.search(string(m.query))
	}
	m.selected = 0
}

func (m *commandPicker) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if m.done {
		return m, nil
	}
	switch msg := message.(type) {
	case pollPickerSize:
		resize, _ := m.checkWindowSize()
		return m, tea.Batch(resize, nextPickerSize())
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.backgroundKnown = true
		return m, nil
	case tea.KeyPressMsg:
		if msg.String() == "enter" {
			// Wait for the new frame before accepting a selection or setup confirmation.
			if resize, ready := m.checkWindowSize(); !ready {
				return m, resize
			}
		}
		if msg.Keystroke() == "ctrl+g" {
			if !msg.IsRepeat {
				m.fullScreen = !m.fullScreen
			}
			return m, nil
		}
		if m.confirmSetup {
			switch msg.String() {
			case "ctrl+c":
				m.done = true
				return m, tea.Quit
			case "esc":
				m.confirmSetup = false
			case "enter":
				if _, fits := m.setupView(); fits {
					m.enableInsertion, m.done = true, true
					return m, tea.Quit
				}
			}
			return m, nil
		}
		switch msg.String() {
		case "tab":
			if !msg.IsRepeat && len(m.query) == 0 && len(m.workflows) != 0 {
				m.allCommands = !m.allCommands
				m.filter()
			}
			return m, nil
		case "f2":
			m.confirmSetup = m.setupPrompt != "" && m.width >= 40 && m.height >= 12
			return m, nil
		case "esc", "ctrl+c":
			m.done = true
			return m, tea.Quit
		case "up", "ctrl+p":
			if m.selected > 0 {
				m.selected--
			}
			return m, nil
		case "down", "ctrl+n":
			if m.selected+1 < len(m.matches) {
				m.selected++
			}
			return m, nil
		case "enter":
			if m.width < 40 || m.height < 12 || len(m.matches) == 0 {
				return m, nil
			}
			m.result = m.candidates[m.matches[m.selected]]
			m.done = true
			return m, tea.Quit
		}
		before := string(m.query)
		m.editQuery(msg)
		if before != string(m.query) {
			m.filter()
		}
		return m, nil
	case tea.PasteMsg:
		if m.confirmSetup {
			return m, nil
		}
		before := string(m.query)
		m.insertQuery(msg.Content)
		if before != string(m.query) {
			m.filter()
		}
		return m, nil
	}
	return m, nil
}

func (m *commandPicker) editQuery(key tea.KeyPressMsg) {
	switch key.String() {
	case "left":
		m.cursor = max(0, m.cursor-1)
	case "right":
		m.cursor = min(len(m.query), m.cursor+1)
	case "home", "ctrl+a":
		m.cursor = 0
	case "end", "ctrl+e":
		m.cursor = len(m.query)
	case "ctrl+u":
		m.query, m.cursor = m.query[m.cursor:], 0
	case "ctrl+k":
		m.query = m.query[:m.cursor]
	case "backspace", "ctrl+h":
		if m.cursor > 0 {
			m.query = append(m.query[:m.cursor-1], m.query[m.cursor:]...)
			m.cursor--
		}
	case "delete", "ctrl+d":
		if m.cursor < len(m.query) {
			m.query = append(m.query[:m.cursor], m.query[m.cursor+1:]...)
		}
	default:
		if key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper) == 0 {
			m.insertQuery(key.Text)
		}
	}
}

func (m *commandPicker) insertQuery(text string) {
	if !validQuery(text) {
		return
	}
	inserted := []rune(text)
	if len(inserted) > 256-len(m.query) {
		inserted = inserted[:256-len(m.query)]
	}
	draft := make([]rune, 0, len(m.query)+len(inserted))
	draft = append(draft, m.query[:m.cursor]...)
	draft = append(draft, inserted...)
	draft = append(draft, m.query[m.cursor:]...)
	m.query = draft
	m.cursor += len(inserted)
}

// Show a window of the query with a terminal-cell cursor, including wide text.
func (m *commandPicker) queryView(width int) (string, int) {
	available := max(1, width-8)
	start := 0
	for start < m.cursor && ansi.StringWidth(string(m.query[start:m.cursor])) >= available {
		start++
	}
	x := ansi.StringWidth(string(m.query[start:m.cursor]))
	text := ansi.Truncate(string(m.query[start:]), available, "…")
	if len(m.query) == 0 {
		text = ansi.Truncate("Type a command or description", available, "…")
	}
	return "Search  " + text, 8 + x
}

func validQuery(text string) bool {
	if len(text) > 4096 || !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

// Match the filter's lowercase substrings without splitting graphemes or
// indexing original text with offsets from Unicode case conversion.
func highlightQuery(text string, words []string, selected bool) string {
	if len(words) == 0 || selected {
		return text
	}
	folded := strings.ToLower(text)
	matched := make([]bool, len(folded))
	for _, word := range words {
		for offset := 0; offset < len(folded); {
			index := strings.Index(folded[offset:], word)
			if index < 0 {
				break
			}
			start := offset + index
			for i := start; i < start+len(word); i++ {
				matched[i] = true
			}
			offset = start + 1
		}
	}
	on, off := ansi.NewStyle().Bold().String(), ansi.NewStyle().Normal().String()
	var out strings.Builder
	offset, active := 0, false
	for len(text) > 0 {
		cluster, _ := ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
		end := offset + len(strings.ToLower(cluster))
		next := slices.Contains(matched[offset:end], true)
		if next != active {
			if next {
				out.WriteString(on)
			} else {
				out.WriteString(off)
			}
			active = next
		}
		out.WriteString(cluster)
		text, offset = text[len(cluster):], end
	}
	if active {
		out.WriteString(off)
	}
	return out.String()
}

// Show complete startup paths before accepting confirmation, even after a resize.
func (m *commandPicker) setupView() (tea.View, bool) {
	width := min(m.width-4, 88)
	if width < 36 || m.height < 12 {
		return tea.NewView("Resize to review setup. Esc goes back."), false
	}
	body := ansi.Hardwrap(ansi.Wrap(m.setupPrompt, width, ""), width, true)
	if strings.Count(body, "\n")+6 >= m.height {
		return tea.NewView("Enlarge the terminal to review setup.\nEsc goes back."), false
	}
	content := "\n  " + lipgloss.NewStyle().Bold(true).Render("Set up prompt insertion") +
		"\n\n  " + strings.ReplaceAll(body, "\n", "\n  ") + "\n\n  Enter enables · Esc goes back"
	return tea.NewView(content), true
}

func (m *commandPicker) View() (view tea.View) {
	// Return to the inline buffer before the final blank frame. Its existing
	// cleanup then clears only the picker, including after a fullscreen exit.
	defer func() { view.AltScreen = m.fullScreen && !m.done }()
	if m.done {
		// The inline renderer shrinks its cursor model before clearing. Keep
		// the search cursor's row in the final blank frame so clearing starts
		// at our origin, not at Search. Pick removes these rows after shutdown.
		return tea.NewView(strings.Repeat("\n", m.closingRows()-1))
	}
	if m.width < 40 || m.height < 12 {
		// Preserve the search cursor's row during a resize as well as on exit.
		warning := ansi.Truncate("Resize to at least 40 x 12. Esc cancels.", max(0, m.width-1), "…")
		return tea.NewView(warning + strings.Repeat("\n", m.closingRows()-1))
	}
	if m.confirmSetup {
		view, _ := m.setupView()
		return view
	}
	width := min(m.width-4, 88)
	framed := m.width >= 60 && m.height >= 16
	frameRows := 0
	frame := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	if framed {
		width = min(m.width-8, 88)
		frameRows = 2
	}
	if m.fullScreen {
		width = m.width - 3
		if framed {
			width -= 4
		}
	}
	strong := lipgloss.NewStyle().Bold(true)
	muted, selected := lipgloss.NewStyle(), strong
	control := lipgloss.NewStyle()
	fill, accent, secondary, edge := "#E9EFFE", "#3159BC", "#657087", "#BAC4D8"
	if m.dark {
		fill, accent, secondary, edge = "#343D58", "#8AA8FF", "#A4ACC2", "#51566B"
	}
	colors := m.color && m.backgroundKnown
	if colors {
		selected = selected.Foreground(lipgloss.Color(accent)).Background(lipgloss.Color(fill))
		control = control.Foreground(lipgloss.Color(accent))
		muted = muted.Foreground(lipgloss.Color(secondary))
		frame = frame.BorderForeground(lipgloss.Color(edge))
	}
	footer := []string{control.Render("↑↓") + " " + muted.Render("choose · ") + control.Render("Enter") + " " + muted.Render(string(m.enterAction)), control.Render("Esc") + " " + muted.Render("cancels")}
	if len(m.matches) == 0 {
		footer = []string{muted.Render("Edit your search · ") + control.Render("Esc") + " " + muted.Render("cancels")}
	}
	if combined := strings.Join(footer, muted.Render(" · ")); ansi.StringWidth(combined) <= width {
		footer = []string{combined}
	}
	if m.setupPrompt != "" {
		hint := control.Render("F2") + " " + muted.Render("shell setup")
		last := len(footer) - 1
		if combined := footer[last] + muted.Render(" · ") + hint; ansi.StringWidth(combined) <= width {
			footer[last] = combined
		} else {
			footer = append(footer, hint)
		}
	}
	sizeAction := "expand"
	if m.fullScreen {
		sizeAction = "compact"
	}
	sizeHint := control.Render("Ctrl+G") + " " + muted.Render(sizeAction)
	last := len(footer) - 1
	gap := width - ansi.StringWidth(footer[last]) - ansi.StringWidth(sizeHint)
	if gap < 2 {
		footer = append(footer, strings.Repeat(" ", max(0, width-ansi.StringWidth(sizeHint)))+sizeHint)
	} else {
		footer[last] += strings.Repeat(" ", gap) + sizeHint
	}
	leadingRows, footerGapRows := 0, 1
	if m.height > 12 {
		leadingRows = 1
	}
	if framed || m.fullScreen {
		leadingRows, footerGapRows = 0, 0
	}
	if m.height-8-leadingRows-frameRows-footerGapRows-len(footer) < 1 {
		footerGapRows = 0
	}
	available := m.height - 8 - leadingRows - frameRows - footerGapRows - len(footer)
	rows := min(6, available)
	count := fmt.Sprintf("%d commands", len(m.matches))
	if m.showingWorkflows() {
		rows = min(len(m.matches), available)
		count = fmt.Sprintf("Workflows %d/%d · Tab all commands", m.selected+1, len(m.matches))
	} else if len(m.query) > 0 {
		count = fmt.Sprintf("%d matches", len(m.matches))
		if len(m.matches) == 1 {
			count = "1 match"
		}
	} else if len(m.matches) == 1 {
		count = "1 command"
	}
	if m.allCommands && len(m.query) == 0 {
		count += " · Tab workflows"
	}
	title := m.title
	if m.showingWorkflows() && ansi.StringWidth(title+" "+count) > width {
		title = "Workflows"
		count = fmt.Sprintf("%d/%d · Tab A–Z", m.selected+1, len(m.matches))
	}
	title = ansi.Truncate(title, width-ansi.StringWidth(count)-1, "…")
	header := strong.Render(title) + strings.Repeat(" ", width-ansi.StringWidth(title)-ansi.StringWidth(count)) + muted.Render(count)
	queryLine, queryCursor := m.queryView(width)
	queryText := strings.TrimPrefix(queryLine, "Search  ")
	if len(m.query) == 0 {
		queryText = muted.Render(queryText)
	}
	queryLine = control.Render("Search") + "  " + queryText
	rule := terminal.SectionDivider(width, colors, fill, edge, secondary)
	words := strings.Fields(strings.ToLower(string(m.query)))
	lines := make([]string, leadingRows)
	lines = append(lines, header, queryLine, rule)
	detailWidth := width - 2
	details := []string{"", "", ""}
	if m.showingWorkflows() {
		c := m.candidates[m.matches[m.selected]]
		details = workflowDetails(c, detailWidth)
	} else if len(m.matches) > 0 {
		candidate := m.candidates[m.matches[m.selected]]
		description := candidate.Description
		if description == "" {
			description = "Edit the command at your prompt before running it."
		}
		description = highlightQuery(description, words, false)
		wrapped := strings.Split(ansi.Wrap(description, detailWidth, ""), "\n")
		for i := 0; i < min(2, len(wrapped)); i++ {
			details[i] = wrapped[i]
		}
		if len(wrapped) > 2 {
			details[1] = ansi.Truncate(wrapped[1], detailWidth-1, "") + "…"
		}
		if ansi.StringWidth(candidate.Command) > width-2 {
			details[0] = ansi.Truncate(description, detailWidth, "…")
			preview := strings.Split(ansi.Hardwrap(highlightQuery(candidate.Command, words, false), detailWidth, false), "\n")
			for i := 0; i < min(2, len(preview)); i++ {
				details[i+1] = preview[i]
			}
			if len(preview) > 2 {
				details[2] = ansi.Truncate(preview[1], detailWidth-1, "") + "…"
			}
		}
	} else {
		details[0] = "Try a broader search."
	}
	for len(details) > 1 && details[len(details)-1] == "" {
		details = details[:len(details)-1]
	}
	if m.fullScreen {
		rows = m.height - leadingRows - frameRows - footerGapRows - len(footer) - 4 - len(details)
	}
	start := max(0, m.selected-rows+1)
	for i := 0; i < rows; i++ {
		index := start + i
		line := ""
		if index < len(m.matches) {
			candidate := m.candidates[m.matches[index]]
			var label string
			if m.showingWorkflows() {
				w := candidate.Workflow
				gap := width - 2 - ansi.StringWidth(w.Title) - ansi.StringWidth(w.Requires)
				label = ansi.Truncate(w.Title, width-2, "…")
				if gap >= 2 {
					access := w.Requires
					if index != m.selected {
						access = muted.Render(access)
					}
					label += strings.Repeat(" ", gap) + access
				}
			} else {
				label = ansi.Truncate(highlightQuery(candidate.Command, words, index == m.selected), width-2, "…")
			}
			line = "  " + label
			if index == m.selected {
				line = "› " + label
				line = selected.Render(line + strings.Repeat(" ", width-ansi.StringWidth(line)))
			}
		} else if len(m.matches) == 0 && i == 0 {
			line = muted.Render("  No matching commands")
		}
		lines = append(lines, line)
	}
	if len(words) > 0 {
		// A wrapped match can continue into omitted rows. End its emphasis
		// before rendering the footer, even when the preview is truncated.
		details[len(details)-1] += ansi.NewStyle().Normal().String()
	}
	carryBold := false
	for i := range details {
		if framed {
			// Detail highlights use only bold and normal intensity. Close each
			// row before its border, then reopen continued matches on the next.
			on, off := ansi.NewStyle().Bold().String(), ansi.NewStyle().Normal().String()
			if carryBold {
				details[i] = on + details[i]
			}
			carryBold = strings.LastIndex(details[i], on) > strings.LastIndex(details[i], off)
			details[i] += off
		}
		details[i] = "  " + details[i]
	}
	lines = append(lines, rule)
	lines = append(lines, details...)
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	cursorX, cursorY := queryCursor+2, 1+leadingRows
	if framed {
		body := frame.Render(strings.Join(lines[leadingRows:], "\n"))
		lines = append(make([]string, leadingRows), strings.Split(body, "\n")...)
		cursorX += 2
		cursorY++
	}
	if footerGapRows > 0 {
		lines = append(lines, "")
	}
	for _, hint := range footer {
		if framed {
			hint = "  " + hint
		}
		lines = append(lines, hint)
	}
	for i, line := range lines {
		lines[i] = "  " + line
	}
	view = tea.NewView(strings.Join(lines, "\n"))
	view.Cursor = tea.NewCursor(cursorX, cursorY)
	view.Cursor.Shape = tea.CursorBar
	return view
}

func workflowDetails(c Candidate, width int) []string {
	// Split at a space so flags such as --dry-run stay intact. When the
	// command exceeds two rows, show the omitted middle and keep its tail.
	first := ansi.Truncate(c.Command, width, "")
	preview := []string{first}
	if first != c.Command {
		if i := strings.LastIndexByte(first, ' '); i > 0 && c.Command[len(first)] != ' ' {
			first = first[:i]
		}
		tail := strings.TrimPrefix(c.Command[len(first):], " ")
		if n := ansi.StringWidth(tail) - width; n > 0 {
			tail = ansi.TruncateLeft(tail, n+1, "…")
		}
		preview = []string{first, tail}
	}
	note := c.Workflow.Detail
	if ansi.StringWidth(c.Workflow.Title+"  "+c.Workflow.Requires) > width {
		note = c.Workflow.Requires + " · " + note
	}
	return append(preview, ansi.Truncate(note, width, "…"))
}

func (m *commandPicker) closingRows() int {
	return min(3, max(1, m.height))
}

// EnterAction describes the selection behavior of the foreground picker.
type EnterAction string

const (
	ShowHelp     EnterAction = "shows help"
	FillPrompt   EnterAction = "fills prompt"
	StageCommand EnterAction = "stages command"
)

type Selection struct {
	Candidate
	EnableInsertion bool
}

// Pick runs the shared local selector. It returns data and never executes it.
// Input and output belong to the foreground terminal, separate from data pipes.
func Pick(ctx context.Context, input, output *os.File, candidates []Candidate, title string, enterAction EnterAction, setupPrompt string, fullScreen bool) (Selection, error) {
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	if input == nil || output == nil || !term.IsTerminal(input.Fd()) || !term.IsTerminal(output.Fd()) || os.Getenv("TERM") == "dumb" {
		return Selection{}, errors.New("command search requires a terminal with cursor support")
	}
	if len(candidates) == 0 {
		return Selection{}, errors.New("no commands to explore")
	}
	for _, candidate := range candidates {
		if !validCommand(candidate.Command) {
			return Selection{}, errors.New("invalid command suggestions")
		}
	}
	width, height, err := term.GetSize(output.Fd())
	if err != nil {
		return Selection{}, errors.New("could not read terminal size")
	}
	m := newCommandPicker(candidates, title, enterAction)
	if runtime.GOOS == "windows" {
		// Windows console resize events may not reach the picker's input handle.
		m.readWindowSize = func() (int, int, error) { return term.GetSize(output.Fd()) }
	}
	m.width, m.height = width, height
	m.setupPrompt = setupPrompt
	m.fullScreen = fullScreen
	m.color = os.Getenv("NO_COLOR") == "" && colorprofile.Detect(output, os.Environ()) >= colorprofile.ANSI256
	programContext, cancel := context.WithCancel(ctx)
	defer cancel()
	tracked := &pickerOutput{File: output, writer: output, cancel: cancel}
	program := tea.NewProgram(m, tea.WithInput(input), tea.WithOutput(tracked), tea.WithContext(programContext), tea.WithWindowSize(width, height))
	_, err = program.Run()
	if err == nil && m.done {
		// Graceful shutdown leaves the cursor at the bottom of the final
		// blank frame. Return to its origin without clearing shell history.
		cleanup := "\r"
		if rows := m.closingRows(); rows > 1 {
			cleanup += ansi.CursorUp(rows - 1)
		}
		_, _ = io.WriteString(tracked, cleanup+ansi.EraseScreenBelow)
	}
	if writeErr := tracked.failure(); writeErr != nil {
		return Selection{}, writeErr
	}
	if err != nil {
		return Selection{}, err
	}
	if !m.enableInsertion && m.result.Command == "" {
		return Selection{}, ErrCanceled
	}
	return Selection{Candidate: m.result, EnableInsertion: m.enableInsertion}, nil
}

// Bubble Tea does not propagate renderer write errors. Preserve those errors
// and stop reading input when the user cannot see the current selection.
type pickerOutput struct {
	*os.File
	writer io.Writer
	cancel context.CancelFunc
	mu     sync.Mutex
	err    error
}

func (output *pickerOutput) WriteString(text string) (int, error) { return output.Write([]byte(text)) }

func (output *pickerOutput) Write(data []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	if output.err != nil {
		return 0, output.err
	}
	n, err := output.writer.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		output.err = err
		output.cancel()
	}
	return n, err
}

func (output *pickerOutput) failure() error {
	output.mu.Lock()
	defer output.mu.Unlock()
	return output.err
}
