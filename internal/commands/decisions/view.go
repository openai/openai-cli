package decisions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/readable"
)

func (m *editor) style(text, light, dark string) string {
	if !m.color || text == "" {
		return text
	}
	if m.dark {
		light = dark
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(light)).Render(text)
}
func (m *editor) accent(s string) string { return m.style(s, "#3159BC", "#8AA8FF") }
func (m *editor) dim(s string) string    { return m.style(s, "#657087", "#A4ACC2") }
func (m *editor) edge(s string) string   { return m.style(s, "#BAC4D8", "#51566B") }
func (m *editor) strong(s string) string { return lipgloss.NewStyle().Bold(m.color).Render(s) }
func fit(s string, w int) string         { return ansi.Truncate(s, max(0, w), "…") }
func padded(s string, w int) string {
	s = fit(s, w)
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

func wrapped(s string, width int) []string {
	var rows []string
	for _, line := range strings.Split(ansi.Wordwrap(s, width, ""), "\n") {
		rows = append(rows, strings.Split(ansi.Hardwrap(line, width, true), "\n")...)
	}
	return rows
}

func (m *editor) fieldRows(w, h int) []string {
	fields := m.fields()
	selected := m.focus
	start := max(0, min(selected-h/2, len(fields)-h))
	var lines []string
	for i := start; i < min(len(fields), start+h); i++ {
		f := fields[i]
		active := selected == i
		label := f.label
		prefix := "  "
		if active {
			prefix = "› "
		}
		var value string
		switch {
		case m.editing && active:
			before := readable.InlineText(string(m.value.Text[:m.value.Cursor]))
			after := readable.InlineText(string(m.value.Text[m.value.Cursor:]))
			space := max(2, w-24)
			if n := ansi.StringWidth(before); n > space {
				before = "…" + ansi.TruncateLeft(before, n-space, "")
			}
			value = before + m.accent("▏") + after
		case f.action == "type":
			value = "‹ " + m.d.questions[m.question].kind + " ›"
		case f.text != nil:
			value = readable.InlineText(*f.text)
			if value == "" {
				hint := "Optional"
				switch f.label {
				case "Input":
					hint = "Text or image"
				case "Question":
					hint = "What should the model decide?"
				case "Model":
					hint = "Enter to select gpt-6-luna"
				}
				if f.action == "option" {
					hint = "Enter a label"
				}
				value = m.dim(hint)
			}
		case f.owner != nil && f.index < len(f.owner.photos):
			value = f.owner.photos[f.index].label()
		case f.action == "review":
			value = "Ctrl+R"
		}
		if active {
			label = m.accent(m.strong(label))
			prefix = m.accent(prefix)
		} else if value == "" {
			label = m.dim(label)
		}
		line := prefix + padded(label, 17) + " " + value
		if !m.editing && (f.label == "Input" || f.label == "Question") && len(fields) < h {
			// Use spare lines for longer prompts without displacing controls.
			extra := h - len(lines) - (len(fields) - i)
			chunks := wrapped(value, w-20)
			if len(chunks) > 1 && len(chunks) <= extra+1 {
				lines = append(lines, prefix+padded(label, 17)+" "+chunks[0])
				for _, part := range chunks[1:] {
					lines = append(lines, strings.Repeat(" ", 20)+part)
				}
				continue
			}
		}
		lines = append(lines, fit(line, w))
	}
	return lines
}

func (m *editor) reviewRows(width int) []string {
	var rows []string
	add := func(s string) { rows = append(rows, wrapped(s, width)...) }
	contentRows := func(c content) {
		if c.text != "" {
			add(readable.InlineText(c.text))
		}
		for _, im := range c.photos {
			add("  Image · " + im.label())
		}
	}
	add(m.dim("Model  ") + readable.InlineText(m.d.model))
	add("")
	add(m.accent("Input"))
	contentRows(m.d.input)
	for i, q := range m.d.questions {
		add("")
		add(m.accent(fmt.Sprintf("%02d  %s   %s", i+1, q.kind, readable.InlineText(q.name))))
		contentRows(q.instructions)
		if q.kind != "predicate" {
			for j, item := range q.options {
				label := "  • "
				if q.kind == "score" {
					label = fmt.Sprintf("  %d  ", j)
				}
				label += readable.InlineText(item.label)
				if item.description != "" {
					label += " · " + readable.InlineText(item.description)
				}
				add(label)
			}
		}
	}
	return rows
}

func (m *editor) hint() string {
	switch m.mode {
	case "review":
		return "y send · API charges may apply · i input · c command · p picture · ↑↓ scroll · Esc edit"
	case "input":
		return "Image bytes omitted · ↑↓ scroll · b back · q quit"
	case "output":
		return "i input · ↑↓ scroll · b back · q quit"
	case "command":
		return "Command includes your input · ↑↓ scroll · Esc back"
	case "remove":
		return "Remove this question?  y remove · Esc keep"
	case "sending":
		return "Sending to the API… · Ctrl+C cancel"
	case "answers":
		return "Enter output · i input · c command · p picture · e edit · ↑↓ scroll · q quit"
	case "picture":
		return "← → switch image · Esc back"
	}
	if m.editing {
		return "Enter apply · Esc undo · Ctrl+U clear · Tab next"
	}
	switch f := m.fields()[m.focus]; f.action {
	case "type":
		return "← → change type · Tab next · n add question · Ctrl+R review"
	case "image":
		return "Enter choose path · Ctrl+D remove · p picture · Ctrl+R review"
	case "option", "detail":
		return "Enter edit · Ctrl+↑↓ move · Ctrl+D remove · p picture · Ctrl+R review"
	}
	return "Tab move · Enter edit · n add question · p picture · Ctrl+R review"
}

func countLabel(n int, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

func (m *editor) View() tea.View {
	if m.width < 40 || m.height < 12 {
		return tea.NewView(fit("Resize to 40 × 12 or press Esc.", m.width-1))
	}
	w := min(136, m.width-1)
	bodyWidth := w - 4
	title := map[string]string{"": "Edit", "remove": "Edit", "review": "Review", "answers": "Results", "sending": "Sending", "picture": "Picture", "command": "Command", "input": "Input JSON", "output": "Output JSON"}[m.mode]
	meta := fmt.Sprintf("Question %d/%d", m.question+1, len(m.d.questions))
	switch m.mode {
	case "answers":
		meta = countLabel(len(m.answers), "answer")
	case "input", "output":
		meta = countLabel(len(m.d.questions), "question")
	case "command":
		meta = m.d.shell
		if meta == "" {
			meta = "bash"
		}
	case "review", "sending":
		meta = countLabel(len(m.d.questions), "question") + " · " + countLabel(len(m.d.slots()), "image")
	case "picture":
		meta = fmt.Sprintf("Image %d/%d", m.photo+1, len(m.d.slots()))
	}
	heading := " Decisions  /  " + title + " "
	if len(m.pages) > 1 {
		name := fmt.Sprintf("Request %d/%d", m.page+1, len(m.pages))
		if m.d.source != "" && w >= 80 {
			name += " · " + fit(readable.InlineText(filepath.Base(m.d.source)), 22)
		}
		meta = name + " · " + meta
	}
	model := readable.InlineText(m.d.model)
	if model != "" && m.mode != "" && m.mode != "review" && ansi.StringWidth(heading+model+meta)+10 < w {
		meta = model + " · " + meta
	}
	meta = fit(meta, w-6-ansi.StringWidth(heading))
	top := m.edge("╭─") + m.strong(heading) + m.edge(strings.Repeat("─", max(0, w-6-ansi.StringWidth(heading+meta)))) + " " + m.dim(meta) + " " + m.edge("─╮")
	footer := []string{m.hint()}
	if m.mode == "" && !m.editing {
		footer = append(footer, m.dim("i input · [ ] switch question · x remove question · Ctrl+N new request · Esc quit"))
	}
	if len(m.pages) > 1 && m.canSwitch() {
		footer = append(footer, m.dim(fmt.Sprintf("1–%d select request · ← → switch request", min(len(m.pages), 9))))
	}
	if m.notice != "" {
		footer = append([]string{m.style(m.notice, "#885B14", "#E2BC79")}, footer...)
	}
	if m.mode == "review" || m.mode == "" && m.notice == "" {
		cmd := readable.InlineText(m.d.command())
		if m.d.changed || m.d.source == "" {
			cmd = cmd + "  (JSON via stdin)"
		}
		if m.mode == "review" {
			parts := strings.Split(ansi.Hardwrap(cmd, w-2, true), "\n")
			footer = append(parts[:min(len(parts), max(1, m.height/4))], footer...)
		} else {
			footer = append([]string{m.dim(fit("$ "+cmd, w-2))}, footer...)
		}
	}
	var final []string
	for _, line := range footer {
		if ansi.StringWidth(line) > w-2 && m.height >= 17 && !strings.HasPrefix(line, "$ ") {
			final = append(final, strings.Split(ansi.Wordwrap(line, w-2, ""), "\n")...)
		} else {
			final = append(final, line)
		}
	}
	footer = final[:min(len(final), m.height-6)]
	h := max(2, min(26, m.height-4-len(footer)))
	if m.mode == "picture" {
		h = min(53, m.height-4-len(footer))
	}
	a := m.currentPhoto()
	left := bodyWidth
	var right []string
	if a != nil && bodyWidth >= 74 && m.mode != "picture" && m.mode != "command" && m.mode != "input" && m.mode != "output" {
		left = (bodyWidth - 3) * 53 / 100
		right = m.picture(a, bodyWidth-left-3, h)
	}
	var rows []string
	switch m.mode {
	case "input", "output":
		raw := m.response
		if m.mode == "input" {
			raw, _ = m.d.request(true)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err != nil {
			rows = []string{"JSON unavailable."}
		} else {
			for line := range strings.SplitSeq(pretty.String(), "\n") {
				rows = append(rows, strings.Split(ansi.Hardwrap(readable.InlineText(line), left, true), "\n")...)
			}
		}
	case "command":
		rows = strings.Split(ansi.Hardwrap(readable.InlineText(m.d.replayCommand()), left, true), "\n")
	case "picture":
		rows = m.picture(a, left, h)
	case "review", "sending":
		rows = m.reviewRows(left)
	case "answers":
		rows = m.answerRows(left)
	default:
		rows = m.fieldRows(left, h)
	}
	offset := min(m.scroll, max(0, len(rows)-h))
	m.scroll = offset
	rows = rows[offset:min(len(rows), offset+h)]
	frame := []string{top}
	height := max(len(rows), len(right))
	for i := 0; i < height; i++ {
		l, r := "", ""
		if i < len(rows) {
			l = rows[i]
		}
		if i < len(right) {
			r = right[i]
		}
		line := padded(l, left)
		if left < bodyWidth {
			line += " " + m.edge("│") + " " + padded(r, bodyWidth-left-3)
		}
		frame = append(frame, m.edge("│ ")+line+m.edge(" │"))
	}
	frame = append(frame, m.edge("╰"+strings.Repeat("─", w-2)+"╯"))
	for _, line := range footer {
		frame = append(frame, " "+fit(line, w-2))
	}
	view := tea.NewView(strings.Join(frame, "\n"))
	if m.mode == "review" && m.reviewPending {
		// An edit repaint can complete while constructing this view. Only
		// count writes after the first review view is ready for rendering.
		m.reviewFrame = m.frames.Load()
		m.reviewPending = false
	}
	return view
}
