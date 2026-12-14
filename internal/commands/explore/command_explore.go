package explore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

// commandExploreError retains fixed diagnostics and the original failure identity.
// Input streams and terminal errors can contain paths, so never expose their text.
type commandExploreError struct {
	message string
	code    int
	cause   error
}

func (e *commandExploreError) Error() string { return e.message }
func (e *commandExploreError) ExitCode() int { return e.code }
func (e *commandExploreError) Unwrap() error { return e.cause }

func exploreFailure(message string, code int, cause error) error {
	return &commandExploreError{message: message, code: code, cause: &localcommands.LocalError{Message: message, Cause: cause}}
}

// Register adds local command search without remote setup.
func Register(root *cli.Command) {
	if root.Command("explore") != nil {
		return
	}
	command := &cli.Command{
		Name:        "explore",
		Metadata:    map[string]any{localcommands.LocalUtilityMetadata: true, "help-command-section": "Local tools"},
		Usage:       "Search local CLI commands and examples without running them.",
		ArgsUsage:   "[SEARCH_TERMS...]",
		Description: "Browse all commands alphabetically with the arrow keys. Type to search the full catalog. With an empty search, press Tab to view common workflows or return to all commands. Without shell integration, Enter shows help. Escape cancels. Press Ctrl+G to expand or compact the panel. Use --full-screen to start expanded.\n\nPass search terms to print matching commands and examples. Search works offline and in pipes.\nWith shell integration, zsh and fish put the selection at your prompt. In Bash 4.3+, press Ctrl+X, then Tab to insert it. If you installed a standalone binary, press F2 when offered to set up insertion.",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "full-screen", Usage: "Start interactive search expanded to fill the terminal."},
			&cli.BoolFlag{Name: "suggestions", Hidden: true},
			&cli.BoolFlag{Name: "shell-integration", Hidden: true},
			&cli.StringFlag{Name: "shell", Hidden: true},
		},
		Action: commandExplore,
	}
	const output = "Search supports auto or text for --format and --format-error."
	command.Metadata["help-content"] = clihelp.Content{
		Description:       command.Description,
		GlobalOptionsNote: output,
		InheritedFlagHelp: map[string]string{
			"format": output, "format-error": output,
			"transform": "Search does not support --transform.", "raw-output": "Search does not support --raw-output.",
			"transform-error": "Search does not support --transform-error.",
		},
		Examples: []clihelp.Example{
			{Description: "Open interactive command search:", Command: "explore"},
			{Description: "Find a command by describing the task:", Command: `explore "count tokens offline"`},
		},
	}
	root.Commands = append(root.Commands, command)
}

// Add a phrase when the ordinary command name and description miss or reverse a user task.
var taskPhrases = map[string][]commandsuggest.TaskPhrase{
	"models list": {
		{Text: "show all available models", AnyWordOrder: true},
		{Text: "see all models", AnyWordOrder: true},
	},
	"images generate": {
		{Text: "image generation"},
		{Text: "make an image", AnyWordOrder: true},
		{Text: "create an image", AnyWordOrder: true},
	},
	// A literal search for "file permissions" also matches unrelated tool settings.
	"files": {
		{Text: "file permissions", AnyWordOrder: true},
		{Text: "permissions for files"},
	},
	"files list": {{Text: "files list permissions"}},
	"files upload": {
		// AnyWordOrder would also promote this command for "files JSONL".
		{Text: "upload a JSONL file"},
		{Text: "upload JSONL file"},
	},
	"tokenizer count": {{Text: "count tokens offline", AnyWordOrder: true}},
	"speak":           {{Text: "text to speech"}, {Text: "text to audio"}, {Text: "read text aloud"}},
	"transcribe":      {{Text: "speech to text"}},
	"audio transcribe": {
		{Text: "transcribe a recording", AnyWordOrder: true},
		{Text: "audio transcript"},
	},
	"audio translate-live": {
		{Text: "live translation"},
		{Text: "replay translation"},
		{Text: "play translated audio"},
	},
	"audio history": {
		{Text: "audio recording history", AnyWordOrder: true},
		{Text: "saved recordings"},
	},
	"audio play": {
		{Text: "play a recording", AnyWordOrder: true},
		{Text: "play an audio recording", AnyWordOrder: true},
		{Text: "play saved speech"},
		{Text: "replay speech"},
	},
	"audio export": {
		{Text: "save a recording", AnyWordOrder: true},
		{Text: "export recording"},
	},
	"audio voices create": {
		{Text: "create a custom voice", AnyWordOrder: true},
		{Text: "clone my voice", AnyWordOrder: true},
		{Text: "voice cloning"},
	},
	"audio voices delete": {{Text: "delete a custom voice", AnyWordOrder: true}},
	"admin org projects create production --geography eu --dry-run": {
		{Text: "create a production project"},
		{Text: "create production project"},
	},
	"org members invite alice@example.com --project production --dry-run": {
		{Text: "invite a teammate"},
		{Text: "invite teammate"},
	},
	"org costs report --period last-month": {
		{Text: "how much did I spend last month"},
		{Text: "how much did we spend last month"},
		{Text: "what did I spend last month"},
		{Text: "what did we spend last month"},
	},
	// The bare audit checks owner access. Only the example asks for last use.
	"org audit --unused-before 2026-09-01": {
		{Text: "stale keys"},
		{Text: "stale API keys"},
		{Text: "stale project keys"},
		{Text: "stale project API keys"},
		{Text: "unused keys"},
		{Text: "unused API keys"},
		{Text: "unused project keys"},
		{Text: "which keys are unused"},
		{Text: "which keys are stale"},
		{Text: "which API keys are unused"},
		{Text: "which API keys are stale"},
		{Text: "which project keys are unused"},
		{Text: "which project keys are stale"},
	},
}

func exploreCandidates(root *cli.Command, native, bash, shell string) []commandsuggest.Candidate {
	help := commandsuggest.CatalogHelp{Command: clihelp.SearchCommandText, Flag: clihelp.SearchFlagText}
	catalog := commandsuggest.Catalog(root, native, taskPhrases, help, clihelp.VisibleCommands, func(command *cli.Command, path string) []commandsuggest.Candidate {
		// Search examples describe queries, not additional destinations.
		if path == "explore" {
			return nil
		}
		if content, _ := command.Metadata["help-content"].(clihelp.Content); content.BashExamples && shell != "bash" && shell != "zsh" {
			return nil
		}
		run := clihelp.ExampleInvocation(command, bash, native)
		var candidates []commandsuggest.Candidate
		for _, example := range clihelp.CommandExamples(command, path) {
			candidates = append(candidates, commandsuggest.Example(run, example.Command, example.Description))
		}
		return candidates
	})
	labelWorkflows(root, catalog, native)
	return catalog
}

func commandExplore(ctx context.Context, command *cli.Command) error {
	root := command.Root()
	format := strings.ToLower(root.String("format"))
	if format != "" && format != "auto" && format != "text" || root.String("transform") != "" || root.Bool("raw-output") {
		return exploreFailure("Command search supports auto or text output formats. Transformations and raw output are unavailable.", 2, nil)
	}
	errorFormat := strings.ToLower(root.String("format-error"))
	if (errorFormat != "" && errorFormat != "auto" && errorFormat != "text") || root.String("transform-error") != "" {
		return exploreFailure("Command search requires auto or text error output without transformations.", 2, nil)
	}
	integration := command.Bool("shell-integration")
	query := strings.Join(strings.Fields(strings.Join(command.Args().Slice(), " ")), " ")
	if command.Bool("full-screen") && command.Args().Len() > 0 {
		return exploreFailure("Use --full-screen without search terms, then type in the interactive search field.", 2, nil)
	}
	if command.Args().Len() > 0 && (query == "" || integration || command.Bool("suggestions") || command.IsSet("shell")) {
		return exploreFailure("Provide nonempty search terms without shell-integration options.", 2, nil)
	}
	if command.Bool("suggestions") && !integration {
		return exploreFailure("Recent suggestions require shell integration.", 2, nil)
	}
	switch command.String("shell") {
	case "", "bash", "zsh", "fish":
	default:
		return exploreFailure("Command insertion supports Bash, zsh, or fish.", 2, nil)
	}
	if err := ctx.Err(); err != nil {
		return exploreFailure("Command search was interrupted.", 130, err)
	}
	shell := command.String("shell")
	if shell == "" {
		shell = terminal.ParentShell(ctx)
	}
	native, bash := clihelp.ShellInvocations(root, clihelp.Invocation(root.Name, os.Args), shell)
	if native == "" && !command.Bool("suggestions") {
		return exploreFailure("Run Explore from Bash, zsh, Fish, or PowerShell 7 (pwsh) to get copyable commands for this executable.", 2, nil)
	}
	if query != "" {
		matches := commandsuggest.Search(exploreCandidates(root, native, bash, shell), query)
		if err := ctx.Err(); err != nil {
			return exploreFailure("Command search was interrupted.", 130, err)
		}
		output := root.Writer
		if output == nil {
			output = os.Stdout
		}
		text := clihelp.SearchResults(command, matches)
		n, err := io.WriteString(output, text)
		if err == nil && n != len(text) {
			err = io.ErrShortWrite
		}
		if err != nil {
			commandsuggest.Invalidate(command)
			return exploreFailure("Could not write command search results.", 1, err)
		}
		return nil
	}
	if !term.IsTerminal(os.Stderr.Fd()) || os.Getenv("TERM") == "dumb" {
		return exploreFailure("Command search needs an interactive terminal with cursor support.", 2, nil)
	}
	if (!integration && (!term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()))) ||
		(integration && !command.Bool("suggestions") && !term.IsTerminal(os.Stdin.Fd())) {
		return exploreFailure("Run openai explore in an interactive terminal without pipes or redirection.", 2, nil)
	}
	var candidates []commandsuggest.Candidate
	title := "Explore commands"
	if command.Bool("suggestions") {
		title = "Recent commands"
		reader := root.Reader
		if reader == nil {
			reader = os.Stdin
		}
		if file, ok := reader.(interface{ Fd() uintptr }); ok && term.IsTerminal(file.Fd()) {
			return exploreFailure("Recent command suggestions require a shell-provided input stream.", 2, nil)
		}
		var err error
		candidates, err = commandsuggest.ReadCandidates(reader)
		if err != nil {
			return exploreFailure("Recent command suggestions are unavailable or invalid. Run a CLI help command and retry.", 2, err)
		}
	} else {
		candidates = exploreCandidates(root, native, bash, shell)
	}
	// Bubble Tea needs the actual Windows stdin handle for cancelable console reads.
	// Standalone Explore has already verified that stdin belongs to a terminal.
	input := os.Stdin
	if runtime.GOOS != "windows" || integration {
		var err error
		input, err = terminal.OpenInputFromOutput(os.Stderr)
		if err != nil {
			return exploreFailure("Could not open the terminal for command search.", 2, err)
		}
		defer input.Close()
	}
	enterAction := commandsuggest.ShowHelp
	var setup exploreInsertionSetup
	switch {
	case !integration:
		setup = insertionSetupForPicker(ctx, terminal.ParentShell(ctx))
	case command.String("shell") == "bash" && !command.Bool("suggestions"):
		enterAction = commandsuggest.StageCommand
	default:
		enterAction = commandsuggest.FillPrompt
	}
	selected, err := commandsuggest.Pick(ctx, input, os.Stderr, candidates, title, enterAction, setup.prompt, command.Bool("full-screen"))
	if errors.Is(err, commandsuggest.ErrCanceled) || errors.Is(err, tea.ErrInterrupted) || errors.Is(err, context.Canceled) {
		return exploreFailure("Command selection canceled.", 130, err)
	}
	if err != nil {
		return exploreFailure("Command search could not finish. Check your terminal and retry.", 1, err)
	}
	output := root.Writer
	if output == nil {
		output = os.Stdout
	}
	if selected.EnableInsertion {
		return applyCommandInsertionSetup(ctx, output, format, setup.shell, "install", setup.targets)
	}
	if integration {
		if _, err := fmt.Fprintln(output, selected.Command); err != nil {
			return exploreFailure("Could not write the selected command.", 1, err)
		}
		return nil
	}
	if err := clihelp.WriteCommandHelp(ctx, selected.HelpCommand(root), output); err != nil {
		return exploreFailure("Could not display help for the selected command.", 1, err)
	}
	if selected.Workflow != nil {
		if err := writeWorkflow(command, output, selected.Candidate); err != nil {
			commandsuggest.Invalidate(command)
			return exploreFailure("Could not display the selected workflow.", 1, err)
		}
	}
	return nil
}
