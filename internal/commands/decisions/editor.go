package decisions

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/forminput"
	"github.com/urfave/cli/v3"
)

// Each open request has independent input, selection and at most one result.
type requestPage struct {
	d                      draft
	focus, question, photo int
	answers                []answer
	response               []byte
}

type editor struct {
	*requestPage
	pages                 []requestPage
	page                  int
	ctx                   context.Context
	out                   *os.File
	send                  submit
	width, height, scroll int
	color, dark           bool
	mode, notice          string
	editing               bool
	value                 forminput.Editor
	preview               thumbnail
	workers               sync.WaitGroup
	frames                *atomic.Uint64
	inputFrame            *atomic.Uint64
	reviewPending         bool
	reviewFrame           uint64
	returnMode            string
	returnScroll          int
	failure               error
}

type reply struct {
	answers  []answer
	response []byte
	err      error
}

type field struct {
	label, action string
	text          *string
	owner         *content
	index         int
}

func (m *editor) fields() []field {
	q := &m.d.questions[m.question]
	rows := []field{{label: "Model", text: &m.d.model}, {label: "Input", text: &m.d.input.text}}
	addImages := func(c *content, label string) {
		for i := range c.photos {
			rows = append(rows, field{label: fmt.Sprintf("%s %d", label, i+1), action: "image", owner: c, index: i})
		}
		rows = append(rows, field{label: "+ " + label, action: "image", owner: c, index: len(c.photos)})
	}
	addImages(&m.d.input, "Input image")
	rows = append(rows, field{label: "Type", action: "type"}, field{label: "Question", text: &q.instructions.text})
	addImages(&q.instructions, "Question image")
	if q.kind != "predicate" {
		for i := range q.options {
			label := fmt.Sprintf("Choice %d", i+1)
			if q.kind == "score" {
				label = fmt.Sprintf("Level %d", i)
			}
			rows = append(rows, field{label: label, text: &q.options[i].label, action: "option", index: i})
			if q.kind == "score" || q.options[i].description != "" {
				rows = append(rows, field{label: "  Description", text: &q.options[i].description, action: "detail", index: i})
			}
		}
		label := "+ Choice"
		if q.kind == "score" {
			label = "+ Level"
		}
		rows = append(rows, field{label: label, action: "add"})
	}
	return append(rows, field{label: "Name", text: &q.name}, field{label: "+ Question", action: "new"}, field{label: "Review", action: "review"})
}

func (m *editor) Init() tea.Cmd { return nil }

func (m *editor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
		if m.mode == "review" && (m.width < 40 || m.height < 12) {
			m.reviewPending = true
		}
	case reply:
		if v.err != nil {
			m.failure = v.err
			return m, tea.Quit
		}
		m.mode, m.answers, m.response, m.scroll = "answers", v.answers, v.response, 0
	case tea.PasteMsg:
		if m.editing {
			m.value.Insert(v.Content)
		}
	case tea.KeyPressMsg:
		return m, m.key(v)
	}
	return m, nil
}

func (m *editor) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		m.failure = cli.Exit("", 130)
		return tea.Quit
	}
	if m.mode == "sending" {
		return nil
	}
	if m.width < 40 || m.height < 12 {
		if key == "esc" && m.editing {
			m.editing = false
		} else if key == "esc" || key == "q" && !m.editing {
			return tea.Quit
		}
		return nil
	}
	m.notice = ""
	if m.canSwitch() && m.selectRequest(key) {
		return nil
	}
	if m.mode != "" {
		return m.modal(key)
	}
	rows := m.fields()
	f := rows[m.focus]
	wasEditing := m.editing
	if m.editing {
		if !m.editField(k, f) {
			return nil
		}
		rows = m.fields()
	}
	q := &m.d.questions[m.question]
	switch key {
	case "q", "esc":
		return tea.Quit
	case "tab", "down":
		m.focus = (m.focus + 1) % len(rows)
	case "shift+tab", "up":
		m.focus = (m.focus + len(rows) - 1) % len(rows)
	case "home":
		m.focus = 0
	case "end":
		m.focus = len(rows) - 1
	case "[", "]":
		step := 1
		if key == "[" {
			step = -1
		}
		m.question = (m.question + len(m.d.questions) + step) % len(m.d.questions)
		m.focus = m.typeRow()
	case "left", "right":
		if f.action == "type" {
			m.changeType(key == "left")
		}
	case "ctrl+up", "ctrl+down":
		if f.action == "option" || f.action == "detail" {
			other := f.index + 1
			if key == "ctrl+up" {
				other = f.index - 1
			}
			if other >= 0 && other < len(q.options) {
				q.options[f.index], q.options[other] = q.options[other], q.options[f.index]
				m.d.changed = true
				for i, row := range m.fields() {
					if row.action == "option" && row.index == other {
						m.focus = i
						break
					}
				}
			}
		}
	case "ctrl+d", "delete":
		switch f.action {
		case "image":
			if f.index < len(f.owner.photos) {
				f.owner.photos = slices.Delete(f.owner.photos, f.index, f.index+1)
				m.d.changed = true
				m.preview = thumbnail{}
			}
		case "option", "detail":
			if len(q.options) <= 2 {
				m.notice = "Keep at least two options."
				break
			}
			q.options = slices.Delete(q.options, f.index, f.index+1)
			m.d.changed = true
			m.focus = min(m.focus, len(m.fields())-1)
		}
	case "x":
		if len(m.d.questions) > 1 {
			m.mode = "remove"
		} else {
			m.notice = "Keep at least one question."
		}
	case "n":
		m.addQuestion()
	case "i":
		m.inspect("input")
	case "p":
		m.showPicture()
	case "ctrl+r":
		m.review()
	case "enter":
		switch f.action {
		case "new":
			m.addQuestion()
		case "review":
			m.review()
		case "type":
			m.changeType(false)
		case "add":
			if q.kind == "score" && len(q.options) >= 10 {
				m.notice = "A question can have up to 10 levels."
				break
			}
			if q.kind == "choice" && len(q.options) >= 255 {
				m.notice = "A question can have up to 255 choices."
				break
			}
			q.options = append(q.options, option{})
			m.d.changed = true
			m.begin("")
		case "image":
			m.begin("")
		default:
			if f.text == &m.d.model && m.d.model == "" {
				// Model selection is explicit. New requests never infer a model.
				m.d.model = "gpt-6-luna"
				m.focus++
				m.d.changed = true
			} else {
				m.begin(*f.text)
			}
		}
	}
	// Typing after Tab must stay in the next text field. In particular,
	// letters like n and q must not become navigation shortcuts.
	if wasEditing && (key == "tab" || key == "shift+tab") && rows[m.focus].text != nil {
		m.begin(*rows[m.focus].text)
	}
	return nil
}

func (m *editor) canSwitch() bool {
	return !m.editing && (m.mode == "" || m.mode == "answers" || m.mode == "input" || m.mode == "output")
}

func (m *editor) selectRequest(key string) bool {
	next := m.page
	switch key {
	case "ctrl+n":
		next = len(m.pages)
		d := draft{shell: m.d.shell, invocation: m.d.invocation, questions: []question{newQuestion()}}
		m.pages = append(m.pages, requestPage{d: d})
	case "left", "right":
		if len(m.pages) < 2 || m.mode == "" && m.focus == m.typeRow() {
			return false
		}
		step := 1
		if key == "left" {
			step = -1
		}
		next = (next + len(m.pages) + step) % len(m.pages)
	default:
		if len(key) != 1 || key[0] < '1' || key[0] > '9' || int(key[0]-'0') > len(m.pages) {
			return false
		}
		next = int(key[0] - '1')
	}
	if m.page == next {
		return true
	}
	previous := m.mode
	m.page, m.requestPage = next, &m.pages[next]
	m.mode, m.scroll, m.preview = "", 0, thumbnail{}
	if len(m.answers) > 0 {
		m.mode = "answers"
	}
	if key != "ctrl+n" && (previous == "input" || previous == "output" && m.mode == "answers") {
		m.inspect(previous)
	}
	return true
}

func (m *editor) typeRow() int { return 3 + len(m.d.input.photos) }

func (m *editor) changeType(back bool) {
	q := &m.d.questions[m.question]
	q.kind, _ = forminput.Cycle([]string{"choice", "predicate", "score"}, q.kind, back)
	m.d.changed = true
}

func (m *editor) addQuestion() {
	if len(m.d.questions) >= 400 {
		m.notice = "A request can have up to 400 questions."
		return
	}
	m.d.questions = append(m.d.questions, newQuestion())
	m.question = len(m.d.questions) - 1
	m.focus = m.typeRow()
	m.d.changed = true
}

func (m *editor) begin(text string) {
	m.editing = true
	m.value = forminput.Editor{Text: []rune(text)}
	m.value.Cursor = len(m.value.Text)
}

// A path becomes a file read only when the operator accepts that field.
func (m *editor) editField(k tea.KeyPressMsg, f field) bool {
	key := k.String()
	switch key {
	case "esc":
		m.editing = false
	case "enter", "tab", "shift+tab", "ctrl+r":
		val := string(m.value.Text)
		if f.owner != nil {
			if val == "" {
				m.notice = "Enter a file path or press Esc to cancel."
				return false
			}
			a := attachment{}
			if f.index < len(f.owner.photos) {
				a.kind = f.owner.photos[f.index].kind
			}
			if err := a.attach(m.ctx, val); err != nil {
				m.notice = err.Error()
				return false
			}
			if f.index == len(f.owner.photos) {
				f.owner.photos = append(f.owner.photos, a)
				m.d.changed = true
			} else {
				if f.owner.photos[f.index].path == "" && f.owner.photos[f.index].url != "" {
					m.d.changed = true
				}
				f.owner.photos[f.index] = a
			}
		} else if val != *f.text {
			*f.text = val
			m.d.changed = true
		}
		m.editing = false
		return key != "enter"
	case "left":
		m.value.Move(-1)
	case "right":
		m.value.Move(1)
	case "ctrl+a", "home":
		m.value.LineStart()
	case "ctrl+e", "end":
		m.value.LineEnd()
	case "ctrl+u":
		m.value.DeleteBefore()
	case "ctrl+w":
		m.value.DeleteWordBefore()
	case "backspace":
		m.value.Backspace()
	case "delete":
		m.value.Delete()
	case "ctrl+j", "shift+enter":
		if f.label == "Input" || f.label == "Question" {
			m.value.Insert("\n")
		}
	default:
		if k.Text != "" {
			m.value.Insert(k.Text)
		}
	}
	return false
}

func (m *editor) review() {
	if err := m.d.validate(); err != nil {
		m.notice = err.Error()
		return
	}
	m.mode, m.scroll = "review", 0
	m.reviewPending = true
}

func (m *editor) showPicture() {
	photos := m.d.slots()
	if len(photos) == 0 {
		m.notice = "Attach an image first."
		return
	}
	if m.mode == "" {
		m.photo = slices.Index(photos, m.currentPhoto())
	}
	m.photo = max(0, min(m.photo, len(photos)-1))
	m.inspect("picture")
}

func (m *editor) inspect(mode string) {
	if m.mode != "input" && m.mode != "output" {
		m.returnMode, m.returnScroll = m.mode, m.scroll
	}
	m.mode, m.scroll = mode, 0
}

func (m *editor) currentPhoto() *attachment {
	slots := m.d.slots()
	if len(slots) == 0 {
		return nil
	}
	if m.mode == "picture" {
		return slots[m.photo]
	}
	f := m.fields()[m.focus]
	if f.owner != nil && f.index < len(f.owner.photos) {
		return &f.owner.photos[f.index]
	}
	if m.focus >= m.typeRow() && len(m.d.questions[m.question].instructions.photos) > 0 {
		return &m.d.questions[m.question].instructions.photos[0]
	}
	return slots[0]
}

func (m *editor) modal(key string) tea.Cmd {
	if m.mode == "remove" {
		if key == "y" {
			m.d.questions = slices.Delete(m.d.questions, m.question, m.question+1)
			m.question = min(m.question, len(m.d.questions)-1)
			m.focus = m.typeRow()
			m.d.changed = true
		}
		m.mode = ""
		return nil
	}
	switch key {
	case "i", "o":
		if m.mode == "review" || m.mode == "answers" || m.mode == "input" || m.mode == "output" {
			if key == "i" {
				m.inspect("input")
			} else if m.response != nil {
				m.inspect("output")
			}
		}
	case "p", "c":
		if m.mode == "review" || m.mode == "answers" {
			if key == "p" {
				m.showPicture()
			} else {
				m.inspect("command")
			}
		}
	case "esc", "b":
		m.back()
	case "q":
		return tea.Quit
	case "up":
		m.scroll = max(0, m.scroll-1)
	case "home":
		m.scroll = 0
	case "end":
		m.scroll = math.MaxInt / 2 // The next render clamps this to the last page.
	case "down":
		m.scroll++
	case "pgdown":
		m.scroll += max(1, m.height-9)
	case "pgup":
		m.scroll = max(0, m.scroll-max(1, m.height-9))
	case "left", "right", "tab", "shift+tab":
		if m.mode == "picture" {
			n := len(m.d.slots())
			step := 1
			if key == "left" || key == "shift+tab" {
				step = -1
			}
			m.photo = (m.photo + n + step) % n
		}
	case "y":
		// Enter only edits and navigates. A queued send key must never
		// submit a draft before a successful terminal write after review.
		if m.mode == "review" {
			if !m.reviewPending && m.inputFrame.Load() > m.reviewFrame {
				return m.run()
			}
			m.notice = "Review the request, then press y to send."
		}
	case "e":
		if m.mode == "answers" {
			m.back()
		}
	case "enter":
		if m.mode == "review" {
			return nil
		}
		if m.mode == "answers" || m.mode == "input" && m.response != nil {
			m.inspect("output")
			return nil
		}
		m.back()
	}
	return nil
}

func (m *editor) back() {
	if m.mode == "picture" || m.mode == "command" || m.mode == "input" || m.mode == "output" {
		m.mode, m.scroll = m.returnMode, m.returnScroll
		if m.mode == "review" {
			m.reviewPending = true
		}
		return
	}
	if m.mode == "answers" {
		m.answers, m.response = nil, nil
	}
	m.mode, m.scroll = "", 0
}

func (m *editor) run() tea.Cmd {
	m.mode = "sending"
	d, ctx, send := m.d, m.ctx, m.send
	// Start and join the worker ourselves. Tea can discard a pending command
	// if cancellation wins the select immediately after Update returns.
	results := make(chan reply, 1)
	m.workers.Go(func() {
		results <- submitDraft(ctx, d, send)
	})
	return func() tea.Msg { return <-results }
}

func submitDraft(ctx context.Context, d draft, send submit) reply {
	body, err := d.request(false)
	if err != nil {
		return reply{err: problem("Check the decision fields before sending.")}
	}
	if ctx.Err() != nil {
		return reply{err: ctx.Err()}
	}
	raw, err := send(ctx, body)
	if err != nil {
		return reply{err: err}
	}
	answers, err := readAnswers(raw, d.questions)
	return reply{answers: answers, response: raw, err: err}
}
