package commands

import (
	"context"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/input"
	"github.com/urfave/cli/v3"
)

// ConfigureAsk reuses the decorated Responses action without forwarding arbitrary
// request fields or hiding responses create.
func ConfigureAsk(root *cli.Command) {
	group := root.Command("responses")
	if group == nil || group.Command("ask") != nil {
		return
	}
	create := group.Command("create")
	if create == nil || create.Action == nil {
		return
	}
	ask := &cli.Command{
		Name:            "ask",
		Usage:           "Ask a question or give instructions for piped text.",
		ArgsUsage:       "PROMPT",
		HideHelpCommand: true,
		Metadata:        map[string]any{resourceCommandMetadata: "responses"},
		Action:          askAction(create.Action),
	}
	for _, flag := range create.Flags {
		switch flag.Names()[0] {
		case "model", "stream", "store", "max-output-tokens", "answer-only":
			ask.Flags = append(ask.Flags, flag)
		}
	}
	configureAskPrompt(ask, "responses ask")
	group.Commands = append(group.Commands, ask)
	if structuralCommand(group) {
		if shortcut := addTaskShortcut(root, ask, "ask", "responses ask"); shortcut != nil {
			configureAskPrompt(shortcut, "ask")
		}
	}
}

func configureAskPrompt(cmd *cli.Command, path string) {
	cmd.Arguments = []cli.Argument{&cli.StringArgs{Name: "prompt", Max: 1}}
	cmd.Metadata["help-content"] = clihelp.Content{
		InputNote: "Pass one quoted prompt. With piped text, the prompt becomes instructions. The CLI prints only the answer by default.",
		Examples:  []clihelp.Example{{Command: path + ` "What is a vector store?"`}},
	}
}

const askInputKey = "responses-ask-input"

// IsAsk marks the invocation that owns stdin, including while waiting for a slow producer.
func IsAsk(cmd *cli.Command) bool {
	return cmd.Metadata[askInputKey] != nil
}

// PrepareAsk runs after stdin conflict checks and file expansion. Neither the
// prompt nor the piped text should be interpreted as a request or file reference.
func PrepareAsk(cmd *cli.Command, fields map[string]any) error {
	prompt := cmd.StringArgs("prompt")[0]
	info, err := os.Stdin.Stat()
	if err != nil {
		return &LocalError{Message: "Could not inspect standard input.", Cause: err}
	}
	// Polling for the first byte would lose input from a slow upstream search.
	if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 && !info.Mode().IsRegular() {
		fields["input"] = prompt
		return nil
	}
	var text strings.Builder
	if _, err := io.Copy(&text, cmd.Metadata[askInputKey].(io.Reader)); err != nil {
		return &LocalError{Message: "Could not read standard input.", Cause: err}
	}
	if strings.TrimSpace(text.String()) == "" || !utf8.ValidString(text.String()) {
		return &LocalError{Message: "Pipe nonempty UTF-8 text into ask."}
	}
	fields["input"], fields["instructions"] = text.String(), prompt
	return nil
}

func askAction(next cli.ActionFunc) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		prompt := cmd.StringArgs("prompt")
		if cmd.Args().Present() || len(prompt) != 1 || strings.TrimSpace(prompt[0]) == "" || !utf8.ValidString(prompt[0]) {
			return &LocalError{Message: "Pass one nonempty UTF-8 prompt in quotes."}
		}
		root := cmd.Root()
		if !cmd.IsSet("answer-only") && (!root.IsSet("format") || root.String("format") == "auto") &&
			root.String("transform") == "" && !root.Bool("raw-output") {
			if err := cmd.Set("answer-only", "true"); err != nil {
				return err
			}
		}
		cmd.Metadata[askInputKey] = input.NewBorrowedFileReader(ctx, os.Stdin)
		defer delete(cmd.Metadata, askInputKey)
		return next(ctx, cmd)
	}
}
