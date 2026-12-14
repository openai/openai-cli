package audio

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/readable"
)

func (m *terminalTranslationModel) resultView(layout translationLayout) tea.View {
	status := m.resultStatus()
	statusStyle := layout.muted
	dot := "● "
	switch status {
	case "Connecting":
		dot = "○ "
	case "Listening", "Translating":
		statusStyle = layout.accent
	case "Completed":
		statusStyle = m.resultColor("#236B43", "#8DC9A0")
	case "Stopped", "Muted":
		statusStyle = m.resultColor("#885B14", "#E2BC79")
	case "Interrupted":
		statusStyle = audioFailureStyle(m.color, m.dark)
	}
	// Keep the lamp in the same terminal cell as the session changes state.
	badge := statusStyle.Render(dot+status) + strings.Repeat(" ", max(0, len("Translating")-len(status)))
	route := m.fieldValue("Source") + " → " + audiolive.LanguageName(m.options.Config.Language)
	hint := ""
	if m.microphoneFinishing() {
		hint = "Finishing translation…"
		if ansi.StringWidth(route)+2+ansi.StringWidth(hint) > layout.width {
			hint = "Finishing…"
		}
	}
	if m.finished && m.result.Complete && m.form.source == translationMicrophone && m.replayDone == nil && m.state.Warning == "" {
		switch {
		case strings.TrimSpace(m.state.Translation) != "" && m.result.AudioBytes == 0:
			hint = "No audio received"
		case m.state.SilenceOnly:
			hint = "Translation audio was silent"
		case m.result.FirstSoundAfterStop:
			hint = "Speech arrived after Stop"
		case !m.options.Listen && m.result.AudioBytes > 0:
			hint = "Live playback was off"
		}
	}
	if status == "Listening" {
		hint = "Speak into your microphone"
		if ansi.StringWidth(route)+2+len(hint) > layout.width {
			hint = "Speak now"
		}
	}
	rows := []string{
		layout.heading(layout.title.Render("Live translation"), badge),
		layout.heading(layout.muted.Render(route), layout.muted.Render(hint)),
		layout.divider,
	}
	footer := m.resultFooter(layout, status)
	if m.finished && m.state.Original == "" && m.state.Translation == "" && m.result.AudioBytes == 0 {
		rows = append(rows, layout.muted.Render("No captions or audio received."))
		if notice := m.resultNotice(); notice != "" {
			rows = append(rows, notice)
		}
		return layout.panel(rows, footer, nil)
	}
	wide := layout.width >= 74
	// Reserve both caption tracks before allocating space to the player.
	minCaptionRows := 6
	if wide {
		minCaptionRows = 3
	}
	available := layout.height - len(rows) - len(footer)
	var destination string
	if m.finished && m.hasResult() {
		switch {
		case m.saved:
			destination = layout.muted.Render("Saved  ") + translationSavedLabel(m.savedPath)
		case m.saving:
			destination = layout.muted.Render("Saving to Translation History…")
		case layout.width < 64 || m.showKeys:
			destination = layout.muted.Render("Save to  ") + "Translation History"
		}
		if destination != "" {
			available--
		}
	}
	detailBudget := max(0, available-minCaptionRows)
	if detailBudget >= 3 {
		detailBudget-- // Keep a gutter above the player when there is room.
	}
	details := m.resultDetails(layout, detailBudget)
	captionBudget := available - len(details)
	captions := m.resultCaptions(layout, max(minCaptionRows, captionBudget), wide)
	rows = append(rows, captions...)
	if len(details) > 0 && len(captions) < captionBudget {
		rows = append(rows, "")
	}
	rows = append(rows, details...)
	if destination != "" {
		rows = append(rows, ansi.Truncate(destination, layout.width, "…"))
	}
	return layout.panel(rows, footer, nil)
}

func (m *terminalTranslationModel) resultStatus() string {
	switch {
	case m.finished && m.result.Complete:
		return "Completed"
	case m.finished && m.stopping && m.lastErr == nil:
		return "Stopped"
	case m.finished:
		return "Interrupted"
	case m.microphoneFinishing():
		return "Stopped"
	case m.stopping || m.state.State == "stopping":
		return "Finishing"
	case m.form.source == translationText || (m.form.source == translationFile && m.state.State == "listening"):
		return "Translating"
	case m.state.State == "listening" && m.microphone != nil && m.microphone.muted():
		return "Muted"
	case m.state.State == "listening":
		return "Listening"
	default:
		return "Connecting"
	}
}

func (m *terminalTranslationModel) resultColor(light, dark string) lipgloss.Style {
	style := lipgloss.NewStyle()
	if !m.color {
		return style
	}
	if m.dark {
		return style.Foreground(lipgloss.Color(dark))
	}
	return style.Foreground(lipgloss.Color(light))
}

func (m *terminalTranslationModel) resultFooter(layout translationLayout, status string) []string {
	if m.microphoneFinishing() {
		var keys [][2]string
		if m.state.AudioBytes > 0 {
			action := "replay"
			if m.replayPending {
				action = "cancel replay"
			}
			keys = append(keys, [2]string{"Space", action})
		}
		if m.savePending {
			keys = append(keys, [2]string{"S", "cancel save"})
		} else {
			keys = append(keys, [2]string{"S", "save"}, [2]string{"Esc", "back"})
		}
		if m.showKeys {
			if !m.savePending {
				keys = append(keys, [2]string{"Q", "exit"})
			}
			return m.shortcuts(layout, len(keys), keys...)
		}
		return translationActionRow(layout, keys)
	}
	if !m.finished {
		switch {
		case status == "Finishing":
			if !m.stopping && m.options.Listen && m.state.AudioBytes > 0 && m.state.Warning == "" {
				return m.shortcuts(layout, 1, [2]string{"Space", "stop playback"}, [2]string{"Ctrl+C", "exit"})
			}
			return m.shortcuts(layout, 1, [2]string{"Ctrl+C", "exit"})
		case m.state.State == "listening":
			keys := [][2]string{{"Space", "stop"}}
			if m.form.source == translationMicrophone {
				action := "mute"
				if status == "Muted" {
					action = "unmute"
				}
				keys = append(keys, [2]string{"M", action})
			}
			return m.shortcuts(layout, 2, keys...)
		default:
			return m.shortcuts(layout, 1, [2]string{"Esc", "cancel"}, [2]string{"Space", "stop"})
		}
	}
	if !m.hasResult() {
		return m.shortcuts(layout, 2, [2]string{"Esc", "back"}, [2]string{"Q", "exit"})
	}
	var keys [][2]string
	if m.result.AudioBytes > 0 {
		action := "play"
		if m.replayDone != nil {
			action = "pause"
		} else if duration := m.result.duration(); duration > 0 && m.seekPosition >= duration {
			action = "replay"
		} else if m.seekPosition > 0 {
			action = "resume"
		}
		keys = append(keys, [2]string{"Space", action})
	} else {
		keys = append(keys, [2]string{"T", "read"})
	}
	if !m.saved && !m.saving {
		action := "save"
		if layout.width >= 64 && !m.showKeys {
			action = "save to Translation History"
		}
		keys = append(keys, [2]string{"S", action})
	} else if m.saved && m.replayDone == nil {
		keys = append(keys, [2]string{"H", "history"})
	}
	if !m.saving {
		keys = append(keys, [2]string{"Esc", "back"})
	}
	if !m.showKeys {
		return translationActionRow(layout, keys)
	}
	if m.result.AudioBytes > 0 {
		keys = append(keys, [2]string{"T", "read"})
		if m.replayDone == nil {
			keys = append(keys, [2]string{"←→", "seek"})
		}
	}
	if !m.saving && m.replayDone == nil {
		keys = append(keys, [2]string{"N", "new"})
		if !m.saved {
			keys = append(keys, [2]string{"H", "history"})
		}
	}
	if m.saving {
		keys = append(keys, [2]string{"Ctrl+C", "exit"})
	} else {
		keys = append(keys, [2]string{"Q", "exit"})
	}
	return m.shortcuts(layout, len(keys), keys...)
}

func translationActionRow(layout translationLayout, keys [][2]string) []string {
	layout.canResize = false
	rows := layout.footer(keys...)
	if len(rows) > 1 {
		// Keep Back visible when a queued action has a longer label.
		return rows
	}
	actions := rows[0]
	help := layout.accent.Render("?") + " " + layout.muted.Render("keys")
	if ansi.StringWidth(actions)+3+ansi.StringWidth(help) > layout.width {
		help = layout.accent.Render("?")
		if ansi.StringWidth(actions)+3 > layout.width {
			return []string{actions}
		}
	}
	return []string{layout.heading(actions, help)}
}

func (m *terminalTranslationModel) resultNotice() string {
	if m.note == translationReplayPrompt {
		return m.translationLayout().muted.Render(m.note)
	}
	if m.note != "" {
		style := m.resultColor("#885B14", "#E2BC79")
		if m.lastErr != nil {
			style = audioFailureStyle(m.color, m.dark)
		}
		return style.Render(audioHistoryCell(m.note))
	}
	if m.state.Warning != "" {
		return m.resultColor("#885B14", "#E2BC79").Render(audioHistoryCell(m.state.Warning))
	}
	return ""
}

func (m *terminalTranslationModel) resultDetails(layout translationLayout, budget int) []string {
	var feedback []string
	if notice := m.resultNotice(); notice != "" {
		feedback = append(feedback, strings.Split(ansi.Wordwrap(notice, layout.width, ""), "\n")...)
	}
	remaining := max(0, budget-len(feedback))
	playerBudget := remaining
	var summary string
	if !m.finished || m.result.AudioBytes == 0 || m.showKeys {
		summary = m.metricSummary()
	}
	var metrics []string
	if summary != "" {
		metrics = strings.Split(ansi.Wordwrap(summary, layout.width, ""), "\n")
		if m.showKeys {
			playerBudget = max(0, remaining-len(metrics))
		} else if playerBudget > 5 {
			playerBudget--
		}
	}
	rows := m.translationAudioRows(layout, playerBudget)
	for _, line := range metrics[:min(len(metrics), remaining-len(rows))] {
		rows = append(rows, layout.muted.Render(line))
	}
	rows = append(rows, feedback...)
	return rows[:min(len(rows), budget)]
}

func (m *terminalTranslationModel) resultCaptions(layout translationLayout, budget int, wide bool) []string {
	const gap = "    "
	leftWidth, rightWidth := layout.width, layout.width
	if wide {
		leftWidth = (layout.width - len(gap)) / 2
		rightWidth = layout.width - leftWidth - len(gap)
	}
	original := m.state.Original
	if original == "" && !m.finished && m.form.source == translationText {
		original = terminalTranslationTail("", m.form.text)
	}
	sourceHint, targetHint := "Waiting for captions…", "Waiting for translation…"
	if m.finished {
		sourceHint, targetHint = "No original captions", "No translated captions"
	}
	// A guess describes the latest sentence only. Never replace translated
	// captions or use an earlier guess while a correction is pending.
	language := audiolive.LanguageName(m.options.Config.Language)
	sameLanguage := m.form.source != translationText && !m.languageGuessPending &&
		strings.TrimSpace(original) != "" && language != "" && m.languageGuess == language
	if sameLanguage {
		targetHint = "Already in " + language + "."
		if action := " Speak another language."; m.resultStatus() == "Listening" && len(targetHint+action)+2 <= rightWidth {
			targetHint += action
		}
	}
	source := terminalCaptionRows(original, layout.muted.Render(sourceHint), leftWidth)
	target := terminalCaptionRows(m.state.Translation, layout.muted.Render(targetHint), rightWidth)

	sourceHeading := layout.title.Render("Original")
	if strings.TrimSpace(m.state.Original) != "" {
		label := layout.muted.Render("Language unsure")
		switch {
		case m.languageGuessPending:
			label = layout.muted.Render("Detecting language…")
		case m.languageGuess != "":
			label = layout.muted.Render("Likely ") + layout.accent.Render(m.languageGuess)
		}
		sourceHeading = ansi.Truncate(sourceHeading+"  "+label, leftWidth, "…")
	}

	sourceRoom, targetRoom := budget-1, budget-1
	if !wide {
		// Reserve both headings and a blank line between tracks.
		room := budget - 3
		sourceRoom = min(len(source), max(room/2, room-len(target)))
		targetRoom = room - sourceRoom
	}
	left := append([]string{sourceHeading}, source[max(0, len(source)-sourceRoom):]...)
	targetHeading := layout.title.Render("Translation")
	if sameLanguage && !m.finished && strings.TrimSpace(m.state.Translation) != "" {
		targetHeading += layout.muted.Render("  Already in " + language)
	}
	right := append([]string{targetHeading}, target[max(0, len(target)-targetRoom):]...)
	if !wide {
		return append(append(left, ""), right...)
	}
	rows := make([]string, max(len(left), len(right)))
	copy(rows, left)
	for i, line := range right {
		rows[i] += strings.Repeat(" ", leftWidth-ansi.StringWidth(rows[i])) + gap + line
	}
	return rows
}

func terminalCaptionRows(text, placeholder string, width int) []string {
	const indent = "  "
	text = strings.TrimSpace(strings.ReplaceAll(readable.Text(text), "\t", "    "))
	if text == "" {
		return []string{indent + placeholder}
	}
	lineWidth := width - len(indent)
	wrapped := ansi.Wordwrap(text, lineWidth, "")
	rows := strings.Split(ansi.Hardwrap(wrapped, lineWidth, false), "\n")
	for i, row := range rows {
		rows[i] = indent + strings.TrimSpace(row)
	}
	return rows
}
