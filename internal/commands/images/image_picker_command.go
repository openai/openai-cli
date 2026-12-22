package images

import (
	"strings"

	"github.com/openai/openai-cli/internal/terminal"
)

// Picker text, including settings restored from history, is already a
// request value. Escape it only when constructing CLI arguments.
func pickerLiteral(value string) string {
	if strings.HasPrefix(value, "@") {
		return `\` + value
	}
	return value
}

func (s imagePickerSettings) args() []string {
	// Keep settings ahead of potentially long prompt text so live previews show
	// setting changes even when the prompt tail needs to be truncated.
	args := []string{"images", "generate",
		"--model", pickerLiteral(s.model), "--size", pickerLiteral(s.size),
		"--quality", pickerLiteral(s.quality), "--output-format", pickerLiteral(s.format),
		"--background", pickerLiteral(s.background), "--count", s.count,
	}
	args = s.appendStudioArgs(args)
	if edit := s.attachments(); len(edit.sources) != 0 {
		args[1] = "edit"
		for _, path := range edit.sources {
			args = append(args, "--image", path)
		}
		if edit.markup != "" {
			args = append(args, "--markup", edit.markup)
		}
	}
	if s.outputDir != "" {
		args = append(args, "--output-dir", s.outputDir)
	}
	return append(args, "--prompt", pickerLiteral(s.prompt))
}

const imagePickerUnsupportedShell = "Use Bash, zsh or fish; PowerShell 7 needs UTF-8 arguments."

type imagePickerConnection struct {
	args    []string
	private bool
}

func (p imagePickerConnection) unavailable(shell string) string {
	if p.private {
		return "The command uses private connection options. Run it in this session."
	}
	if terminal.ShellQuoter(shell) == nil {
		return imagePickerUnsupportedShell
	}
	return ""
}

func (p imagePickerConnection) display(args []string, shell string) (command, unavailable string) {
	if why := p.unavailable(shell); why != "" {
		return "", why
	}
	command = terminal.FormatCommand(append(p.args[:len(p.args):len(p.args)], args...), shell)
	if command == "" {
		return "", imagePickerUnsupportedShell
	}
	return command, ""
}
