package skills

import (
	"context"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

// Selection contains literal values reviewed in the terminal.
type Selection struct {
	ID, Name, Version, Input string
}

const selectionKey = "skills-use-selection"

// FromPicker reports whether the user confirmed a task in the terminal.
func FromPicker(cmd *cli.Command) bool {
	_, ok := cmd.Metadata[selectionKey].(Selection)
	return ok
}

func Use(next cli.ActionFunc, choose func(context.Context, *cli.Command) (Selection, error)) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Args().Present() {
			return &commands.LocalError{Message: "Use --skill-id and --input, or run openai skills use without arguments."}
		}
		if interactive(cmd) {
			selection, err := choose(ctx, cmd)
			if err != nil {
				return err
			}
			if selection.Version == "" || selection.Version == "latest" {
				return &commands.LocalError{Message: "Choose a numbered skill version."}
			}
			// Show the answer, without the intervening Hosted Shell transcript.
			if err := cmd.Set("answer-only", "true"); err != nil {
				return err
			}
			cmd.Metadata[selectionKey] = selection
			defer delete(cmd.Metadata, selectionKey)
		} else if !validID(cmd.String("skill-id")) {
			return &commands.LocalError{Message: "Supply --skill-id and --input, or run openai skills use in an interactive terminal."}
		} else if cmd.IsSet("version") && !numbered(cmd.String("version")) && cmd.String("version") != "latest" {
			return &commands.LocalError{Message: "Use a positive version number or latest. Omit --version to use the default."}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := next(ctx, cmd); err != nil {
			return err
		}
		// Keep the model's answer first. Only the interactive picker gets a
		// receipt for the selection, which does not prove the model read it.
		if selected, ok := cmd.Metadata[selectionKey].(Selection); ok {
			style := listview.NewFieldStyle(terminal.ColorProfile(os.Stdout, os.Environ(), true), os.Getenv("COLORFGBG"))
			_, err := io.WriteString(output.Writer{Context: ctx, Sink: cmd.Root().Writer},
				"\n"+style.Label("Selected skill:")+" "+readable.InlineText(selected.Name)+"  v"+readable.InlineText(selected.Version)+"\n")
			return err
		}
		return nil
	}
}

func interactive(cmd *cli.Command) bool {
	root := cmd.Root()
	for _, flag := range cmd.Flags {
		if flag.IsSet() {
			return false
		}
	}
	for _, name := range []string{"format", "format-error", "transform", "transform-error", "raw-output", "quiet", "debug"} {
		if root.IsSet(name) {
			return false
		}
	}
	return root.Writer == os.Stdout && term.IsTerminal(os.Stdin.Fd()) &&
		terminal.AutomaticPresentation(root.String("format"), term.IsTerminal(os.Stdout.Fd()), os.Getenv)
}

func validID(s string) bool {
	return s != "" && s != "." && s != ".." && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 64 &&
		!strings.ContainsAny(s, "/\\?#") && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0
}

func numbered(v string) bool {
	return v != "" && v[0] != '0' && strings.Trim(v, "0123456789") == ""
}

// PrepareUse runs after request input resolution. Picker values must never go
// through flag parsing, @file expansion, or automatic JSON interpretation.
func PrepareUse(cmd *cli.Command, body any) error {
	fields, ok := body.(map[string]any)
	if !ok || fields == nil {
		return &commands.LocalError{Message: "Pass --input or pipe a JSON object with an input field."}
	}
	selection, fromPicker := cmd.Metadata[selectionKey].(Selection)
	if fromPicker {
		fields["input"] = selection.Input
	} else {
		selection.ID, selection.Version = cmd.String("skill-id"), cmd.String("version")
	}
	for _, key := range []string{"instructions", "tools", "tool_choice", "skill_id", "version"} {
		if _, exists := fields[key]; exists {
			return &commands.LocalError{Message: "Use --skill-id and optional --version. For custom tools or instructions, use openai responses create."}
		}
	}
	switch input := fields["input"].(type) {
	case string:
		ok = strings.TrimSpace(input) != ""
	case []any:
		ok = len(input) > 0
	default:
		ok = false
	}
	if !ok {
		return &commands.LocalError{Message: "Supply a task with --input or pipe a JSON object with an input field."}
	}
	ref := map[string]any{"type": "skill_reference", "skill_id": selection.ID}
	if selection.Version != "" {
		ref["version"] = selection.Version
	}
	fields["instructions"] = "Use the attached skill for this task. Read its SKILL.md in Hosted Shell first. If you cannot use it, say so."
	fields["tools"] = []any{map[string]any{
		"type":        "shell",
		"environment": map[string]any{"type": "container_auto", "skills": []any{ref}},
	}}
	return nil
}
