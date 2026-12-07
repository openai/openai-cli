package skills

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/forminput"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v3"
	"github.com/urfave/cli/v3"
)

// Only the caller can send the reviewed request.
func pick(ctx context.Context, in, out *os.File, catalog []openai.Skill, versions func(context.Context, string) ([]openai.SkillVersion, error)) (Selection, error) {
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	if len(catalog) == 0 {
		return Selection{}, errors.New("no skills found in this project")
	}
	width, height, err := term.GetSize(out.Fd())
	if err != nil {
		return Selection{}, err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	m := &usePicker{ctx: ctx, catalog: catalog, load: versions, width: width, height: height}
	m.filter()
	profile := terminal.ColorProfile(out, os.Environ(), true)
	m.color = profile != colorprofile.NoTTY
	m.trueColor = profile == colorprofile.TrueColor
	m.dark, m.known = terminal.BackgroundHint(os.Getenv("COLORFGBG"))
	writer := pickerWriter{output.TerminalWriter{
		Writer: output.Writer{Context: context.Background(), Sink: out}, File: out,
	}, stop, &m.writes}
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(writer),
		tea.WithWindowSize(width, height), tea.WithColorProfile(profile))
	_, err = p.Run()
	if cause := context.Cause(ctx); cause != nil {
		return Selection{}, cause
	}
	if err != nil {
		return Selection{}, err
	}
	if m.err != nil {
		return Selection{}, m.err
	}
	if !m.confirmed {
		return Selection{}, cli.Exit("", 130)
	}
	return Selection{ID: m.skill().ID, Name: m.selectedName(), Version: m.versions[m.version].Version, Input: string(m.task.Text)}, nil
}

// A failed review display must never authorize a request.
type pickerWriter struct {
	output.TerminalWriter
	stop   context.CancelCauseFunc
	writes *atomic.Uint64
}

func (w pickerWriter) Write(data []byte) (int, error) {
	n, err := w.Writer.Write(data)
	if err != nil {
		w.stop(err)
	} else if n > 0 {
		w.writes.Add(1)
	}
	return n, err
}

type useStep int

const (
	chooseSkill useStep = iota
	loadVersions
	chooseVersion
	enterTask
	reviewTask
)

type usePicker struct {
	ctx                              context.Context
	catalog                          []openai.Skill
	load                             func(context.Context, string) ([]openai.SkillVersion, error)
	pending                          context.Context
	cancel                           context.CancelFunc
	matches                          []int
	selected, version                int
	versions                         []openai.SkillVersion
	search, task                     forminput.Editor
	step                             useStep
	yes, confirmed, done, reviewHint bool
	writes                           atomic.Uint64
	beforeChoice                     uint64
	lastReviewInput                  time.Time
	err                              error
	width, height, offset            int
	color, trueColor, dark, known    bool
	expanded                         bool
}

type versionsLoaded struct {
	request context.Context
	items   []openai.SkillVersion
	err     error
}

func (m *usePicker) Init() tea.Cmd { return nil }

func (m *usePicker) filter() {
	q := strings.ToLower(strings.TrimSpace(string(m.search.Text)))
	m.selected, m.matches = 0, m.matches[:0]
	for i, skill := range m.catalog {
		if strings.Contains(strings.ToLower(skill.Name), q) || strings.Contains(strings.ToLower(skill.ID), q) {
			m.matches = append(m.matches, i)
		}
	}
}

func (m *usePicker) skill() *openai.Skill {
	return &m.catalog[m.matches[m.selected]]
}

func (m *usePicker) selectedName() string {
	if name := m.versions[m.version].Name; name != "" {
		return name
	}
	return m.skill().Name
}

func (m *usePicker) back() tea.Cmd {
	m.yes = false
	switch m.step {
	case chooseSkill:
		m.done = true
		return tea.Quit
	case loadVersions:
		m.cancel()
		m.pending = nil
		m.step = chooseSkill
	case chooseVersion:
		m.step = chooseSkill
	default:
		m.step--
	}
	return nil
}

const reviewQuiet = 50 * time.Millisecond

func (m *usePicker) advance() tea.Cmd {
	switch m.step {
	case chooseSkill:
		if len(m.matches) == 0 {
			return nil
		}
		m.step = loadVersions
		request, cancel := context.WithCancel(m.ctx)
		m.pending, m.cancel = request, cancel
		id := m.skill().ID
		return func() tea.Msg {
			items, err := m.load(request, id)
			return versionsLoaded{request, items, err}
		}
	case chooseVersion:
		m.step, m.reviewHint = enterTask, false
	case enterTask:
		if strings.TrimSpace(string(m.task.Text)) != "" {
			m.step, m.yes, m.offset = reviewTask, true, 0
			m.reviewHint = false
			m.beforeChoice = m.writes.Load()
			m.lastReviewInput = time.Now()
		}
	case reviewTask:
		// A queued Enter must not send before the selection is visible.
		m.done = true
		m.confirmed = m.yes && m.writes.Load() > m.beforeChoice && time.Since(m.lastReviewInput) >= reviewQuiet
		return tea.Quit
	}
	return nil
}

func (m *usePicker) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if m.done {
		return m, nil
	}
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.step == reviewTask && !m.fits() {
			m.yes = false
		}
	case versionsLoaded:
		if m.step != loadVersions || msg.request != m.pending {
			return m, nil
		}
		m.cancel()
		m.pending = nil
		if msg.err != nil || len(msg.items) == 0 {
			m.err, m.done = msg.err, true
			if m.err == nil {
				m.err = errors.New("no versions found for this skill")
			}
			return m, tea.Quit
		}
		m.step, m.versions, m.version = chooseVersion, msg.items, 0
		for i, item := range msg.items {
			if item.Version == m.skill().DefaultVersion {
				m.version = i
				break
			}
		}
	case tea.PasteMsg:
		if m.step == reviewTask {
			m.yes, m.lastReviewInput = false, time.Now()
		}
		if m.fits() && (m.step == enterTask || m.step == chooseSkill) {
			m.edit("", msg.Content)
		}
	case tea.KeyPressMsg:
		key := msg.String()
		if m.step == reviewTask && key != "enter" {
			// A long burst can span several renders. Require a break in input
			// before Right, even for terminals without key-repeat metadata.
			now := time.Now()
			quiet := now.Sub(m.lastReviewInput) >= reviewQuiet
			m.lastReviewInput = now
			writes := m.writes.Load()
			switch key {
			case "right":
				if !quiet || msg.IsRepeat {
					m.yes = false
				} else if !m.yes && m.fits() && writes > m.beforeChoice {
					m.yes, m.beforeChoice = true, writes
				}
			case "up", "down", "ctrl+g":
				// Reading the review preserves the selected action.
			default:
				m.yes = false
			}
		}
		switch key {
		case "ctrl+c":
			m.done = true
			return m, tea.Quit
		case "esc":
			return m, m.back()
		case "ctrl+g":
			if !msg.IsRepeat {
				m.expanded = !m.expanded
			}
			return m, nil
		}
		if !m.fits() {
			return m, nil
		}
		// Some terminals cannot distinguish a held Enter from separate presses.
		// Use a different key to open review so Enter alone cannot send a task.
		if m.step == enterTask && key == "enter" {
			m.reviewHint = true
			return m, nil
		}
		if !msg.IsRepeat && (key == "enter" || (m.step == enterTask && key == "tab")) {
			return m, m.advance()
		}
		switch m.step {
		case chooseSkill, chooseVersion:
			index, size := &m.selected, len(m.matches)
			if m.step == chooseVersion {
				index, size = &m.version, len(m.versions)
			}
			switch key {
			case "up":
				*index = max(0, *index-1)
			case "down":
				*index = max(0, min(size-1, *index+1))
			default:
				if m.step == chooseSkill {
					m.edit(key, msg.Text)
				}
			}
		case enterTask:
			m.edit(key, msg.Text)
		case reviewTask:
			switch key {
			case "up":
				m.offset = max(0, m.offset-1)
			case "down":
				m.offset++
			}
		}
	}
	return m, nil
}

func (m *usePicker) edit(key, text string) {
	e := &m.task
	if m.step == chooseSkill {
		e = &m.search
	}
	switch key {
	case "backspace":
		e.Backspace()
	case "delete":
		e.Delete()
	case "left":
		e.Move(-1)
		return
	case "right":
		e.Move(1)
		return
	case "ctrl+a", "home":
		e.Cursor = 0
		return
	case "ctrl+e", "end":
		e.Cursor = len(e.Text)
		return
	case "ctrl+u":
		e.DeleteBefore()
	case "ctrl+w":
		e.DeleteWordBefore()
	default:
		if text == "" {
			return
		}
		e.Insert(text)
	}
	if m.step == chooseSkill {
		m.filter()
	}
}
