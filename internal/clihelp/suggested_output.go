package clihelp

import (
	"io"
	"os"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/urfave/cli/v3"
)

// An output is supplied only by the human-readable presenter. Formatting an
// error for JSON or a diagnostic comparison must not register an action.
func SuggestedCommand(command *cli.Command, outputs []io.Writer, text string) string {
	if len(outputs) == 0 {
		return text
	}
	if presenter, ok := outputs[0].(*SuggestedText); ok {
		presenter.commands = append(presenter.commands, text)
		return text
	}
	return commandsuggest.RecordTo(command, outputs[0], text)
}

// Automatically derived paths must consist of literal shell words. Explicit
// examples use SuggestedCommand and retain their author's intended quoting.
func SuggestedCommandPath(command *cli.Command, outputs []io.Writer, text string) string {
	if !ShellSafeCommandPath(command) {
		return text
	}
	return SuggestedCommand(command, outputs, text)
}

// SuggestedSpelling emphasizes a correction without offering it for shell insertion.
func SuggestedSpelling(outputs []io.Writer, text string) string {
	if len(outputs) != 0 {
		if p, ok := outputs[0].(*SuggestedText); ok {
			p.correction = text
		}
	}
	return text
}

// Escape the complete readable result before adding trusted insertion links.
// The writer carries only explicitly declared commands, never discovered prose.
type SuggestedText struct {
	io.Writer
	command     *cli.Command
	destination io.Writer
	commands    []string
	correction  string // Declared spelling shown inline, never a shell insertion.
}

// NewSuggestedText prepares readable output containing explicitly declared suggestions.
func NewSuggestedText(out io.Writer, command *cli.Command) *SuggestedText {
	return NewSuggestedTextTo(out, out, command)
}

// NewSuggestedTextTo separates a wrapped writer from its terminal destination.
func NewSuggestedTextTo(out, destination io.Writer, command *cli.Command) *SuggestedText {
	return &SuggestedText{Writer: out, destination: destination, command: command}
}

// WithHelp adds a local command reference when a terminal error has no specific command to run.
func (p *SuggestedText) WithHelp(message string, command *cli.Command) string {
	if !welcomeTerminal(p.destination) || command == nil || message == "" {
		return message
	}
	// Some error handlers replace an earlier diagnostic after formatting it.
	if slices.ContainsFunc(p.commands, func(run string) bool { return strings.Contains(message, run) }) {
		return message
	}
	path := command.Path()[1:]
	if len(path) > 0 && path[0] == "help" {
		path = path[1:]
	}
	run := recoveryHelpCommand(command, strings.Join(path, " "))
	if run == "" {
		return message
	}
	p.commands = append(p.commands, run)
	if strings.HasSuffix(message, "\n  "+run) {
		return message
	}
	return message + "\nCommand help\n  " + run
}

// WriteText escapes text before rendering trusted insertion links.
func (p *SuggestedText) WriteText(text string) error {
	text = readable.Text(text)
	if len(p.commands) > 0 || p.correction != "" {
		style := newHelpStyle(helpOutputProfile(p.destination))
		action := style.section
		if backgroundFromHint(os.Getenv("COLORFGBG")) == unknownBackground {
			action = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
		}
		spans := append(p.commands, p.correction)
		text = commandsuggest.RenderText(text, spans, func(span string) string {
			if span != p.correction {
				span = commandsuggest.RecordTo(p.command, p.destination, span)
			}
			return style.render(action, span)
		})
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	n, err := io.WriteString(p.Writer, text)
	if err == nil && n != len(text) {
		err = io.ErrShortWrite
	}
	if err != nil {
		commandsuggest.Invalidate(p.command)
	}
	return err
}
