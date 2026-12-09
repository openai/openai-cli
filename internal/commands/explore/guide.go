package explore

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commandsuggest"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

// The guide builds arguments from installed actions, never from example text.
func canGuide(c *cli.Command) bool {
	return c != nil && !c.Hidden && c.Action != nil && !c.SkipFlagParsing &&
		c.Metadata["help-command-section"] != "Retired commands" &&
		c.Name != "explore" && len(c.VisibleCommands()) == 0 && guideHasFields(c)
}

func guideTarget(root *cli.Command, words []string) (*cli.Command, []string) {
	target := root
	var path []string
	for _, word := range words {
		target = target.Command(word)
		if target == nil || target.Hidden || target.Metadata["help-command-section"] == "Retired commands" {
			return nil, nil
		}
		path = append(path, target.Name)
	}
	if len(path) == 0 || !canGuide(target) {
		return nil, nil
	}
	return target, path
}

// Keep request selection consistent with the preview. Never serialize a
// credential, request header or private key path into a command line.
func guideOptions(root *cli.Command) ([]string, bool) {
	args, omit := requestconfig.NextCommandOptions(root)
	if omit {
		return nil, false
	}
	for _, flag := range root.Flags {
		if !flag.IsSet() {
			continue
		}
		name := flag.Names()[0]
		switch name {
		case "format", "format-error":
			args = append(args, "--"+name+"="+root.String(name))
		case "api-key", "admin-api-key", "webhook-secret", "profile", "organization", "project", "base-url",
			requestconfig.MTLSClientCertFileFlag, requestconfig.MTLSClientKeyFileFlag:
			// NextCommandOptions checked these against the inherited environment.
		default:
			return nil, false
		}
	}
	return args, true
}

func runGuide(ctx context.Context, root *cli.Command, words []string, shell string) error {
	target, path := guideTarget(root, words)
	if target == nil {
		return exploreFailure("Choose a command with guided inputs in openai explore.", 2, nil)
	}
	opts, ok := guideOptions(root)
	if !ok {
		return exploreFailure("Guided input cannot preserve these global options. Run the command directly instead.", 2, nil)
	}
	fields := guideFields(root, target)
	// A non-shell parent can still use the guide. Label the preview's dialect.
	dialect := shell
	if terminal.ShellQuoter(dialect) == nil {
		dialect = "bash"
		if runtime.GOOS == "windows" {
			dialect = "pwsh"
		}
	}
	m := newGuide(fields, path, opts, clihelp.RecoveryInvocation(root, dialect), dialect)
	m.secrets = requestconfig.ConfiguredCredentials(root, os.LookupEnv)
	m.readSize = func() (int, int, error) { return term.GetSize(os.Stderr.Fd()) }
	width, height, err := m.readSize()
	if err != nil {
		return exploreFailure("Could not read the terminal size for guided input.", 2, err)
	}
	m.width, m.height = width, height
	err = commandsuggest.RunPicker(ctx, m, os.Stdin, os.Stderr, width, height, nil)
	if errors.Is(err, tea.ErrInterrupted) || ctx.Err() != nil {
		return exploreFailure("Guided input canceled.", 130, err)
	}
	if err != nil {
		return exploreFailure("Guided input could not finish. Check your terminal and retry.", 1, err)
	}
	switch m.action {
	case guidePrint:
		out := root.Writer
		if out == nil {
			out = os.Stdout
		}
		line := m.preview + "\n"
		n, err := io.WriteString(out, line)
		if err == nil && n != len(line) {
			err = io.ErrShortWrite
		}
		if err != nil {
			return exploreFailure("Could not print the reviewed command.", 1, err)
		}
		return nil
	case guideRun:
		return runReviewedCommand(ctx, m.argv)
	default:
		return exploreFailure("Guided input canceled.", 130, nil)
	}
}

// A fresh process runs the ordinary parser, request policy and confirmations.
// Neither the quoted preview nor a shell participates in execution.
func runReviewedCommand(ctx context.Context, argv []string) error {
	binary, err := os.Executable()
	if err != nil {
		return exploreFailure("Could not locate this CLI executable.", 1, err)
	}
	child := exec.CommandContext(ctx, binary, argv...)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = child.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return cli.Exit("", 130)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() < 0 {
			return cli.Exit("", 130)
		}
		return cli.Exit("", exit.ExitCode())
	}
	return exploreFailure("Could not start the reviewed command.", 1, err)
}

// Keep explicit false, leading dashes, and repeated values unambiguous.
func guideArguments(base []string, fields []guideEntry) []string {
	args := append([]string(nil), base...)
	var operand string
	for _, entry := range fields {
		value := string(entry.input.Text)
		if value == "" {
			continue
		}
		if entry.positional {
			operand = value
			continue
		}
		name := entry.label()
		if entry.boolean || strings.HasPrefix(value, "-") {
			args = append(args, name+"="+value)
		} else {
			args = append(args, name, value)
		}
	}
	if operand != "" {
		if strings.HasPrefix(operand, "-") {
			args = append(args, "--")
		}
		args = append(args, operand)
	}
	return args
}
