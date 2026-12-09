package clihelp

import (
	"context"
	"io"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

// RecoveryMessage uses parsed positions, never the diagnostic text or
// original argv. The parser has already removed recognized flags and values.
func RecoveryMessage(command *cli.Command, output ...io.Writer) string {
	if command != nil {
		command = command.Root()
	}
	for command != nil && command.Args() != nil && command.Args().Present() {
		name := command.Args().First()
		if next := command.Command(name); next != nil {
			command = next
			continue
		}
		helpRequested := false
		if cli.HelpFlag != nil {
			helpRequested = slices.ContainsFunc(cli.HelpFlag.Names(), command.Bool)
		}
		return RecoveryAt(command, name, command.Args().Tail(), helpRequested, output...)
	}
	return RecoveryAt(command, "", nil, false, output...)
}

// RecoveryAt emits help for declared command names. A corrected group
// can retain an exact descendant path, but never an operand or an option value.
// Running the original operation requires keeping its private request context.
func RecoveryAt(command *cli.Command, name string, remaining []string, helpRequested bool, output ...io.Writer) string {
	message := "Unknown command."
	if helpRequested {
		message = "Unknown help topic."
	}
	if command == nil {
		return message + " Run openai help to see commands."
	}
	interactive := TerminalErrorOutput(output)
	root := command.Root()
	rootAuth := command == root && strings.EqualFold(name, "auth")
	login := strings.EqualFold(name, "login") && (command == root || command == root.Command("auth"))
	if rootAuth || login {
		if help := root.Command("help"); help != nil && help.Command("setup") != nil {
			if interactive {
				return "This CLI uses an API key. " + inlineHelp(help.Command("setup"), "setup", "Run ", " for setup instructions.", output)
			}
			guide := recoveryHelpCommand(help.Command("setup"), "setup")
			if guide == "" {
				return "This CLI uses an API key. Use the same executable with help setup for instructions."
			}
			return "This CLI uses an API key. Open the setup guide with\n  " + SuggestedCommandPath(help.Command("setup"), output, guide)
		}
	}
	if command.Suggest {
		candidates := VisibleCommands(command)
		for _, child := range command.Commands {
			// Help is not a help topic, but its spelling must still outrank
			// unrelated commands when the user mistypes it.
			if child.Name == "help" && !child.Hidden {
				candidates = append(candidates, child)
			}
			compatibility, _ := child.Metadata["command-compatibility-alias"].(bool)
			if child.Hidden && compatibility && (strings.Contains(name, ":") || WithinOneEdit(strings.ToLower(name), strings.ToLower(child.Name))) {
				candidates = append(candidates, child)
			}
		}
		if target := suggestCommandTarget(candidates, name); target != nil && recoveryCommandVisible(target) {
			path := append(append([]string(nil), command.Path()[1:]...), target.Name)
			for _, token := range remaining {
				if strings.HasPrefix(token, "-") {
					break
				}
				next := target.Command(token)
				if next == nil || !recoveryCommandVisible(next) {
					break
				}
				path = append(path, next.Name)
				target = next
			}
			if interactive {
				topic := strings.Join(path, " ")
				if !helpRequested && ShellSafeCommandPath(target) {
					return message + " Try '" + topic + "'."
				}
				return message + " " + inlineHelp(target, topic, "Try ", ".", output)
			}
			executable := DisplayInvocation(command.Root())
			invocation := executable + " help"
			if len(path) > 0 {
				invocation += " " + strings.Join(path, " ")
			}
			message += " Run this help command"
			if executable == "go run ./cmd/openai" {
				message += " from the CLI repository root"
			}
			message += " to check the spelling.\n  " + SuggestedCommandPath(target, output, invocation)
			if !helpRequested {
				message += "\nEdit your original command and run it again with the same options and arguments."
			}
			return message
		}
	}
	if interactive {
		return message + " " + inlineHelp(command, strings.Join(command.Path()[1:], " "), "Run ", " to see available commands.", output)
	}
	invocation := DisplayInvocation(command.Root()) + " help"
	if path := command.Path(); len(path) > 1 {
		invocation += " " + strings.Join(path[1:], " ")
	}
	return message + " Run " + SuggestedCommandPath(command, output, invocation) + " to see commands."
}

// OptionHelp points to the current command when the parser cannot suggest a correction.
func OptionHelp(command *cli.Command, output []io.Writer) string {
	if command == nil {
		return "Use the same executable with --help."
	}
	path := command.Path()[1:]
	if len(path) > 0 && path[0] == "help" {
		path = path[1:]
	}
	return inlineHelp(command, strings.Join(path, " "), "Run ", " to see available options.", output)
}

func inlineHelp(command *cli.Command, topic, prefix, suffix string, output []io.Writer) string {
	run := recoveryHelpCommand(command, topic)
	if run == "" {
		return "Use the same executable with --help."
	}
	display := SuggestedCommandPath(command, output, run)
	// Shell-quoted paths already carry their own quotation marks.
	if !strings.ContainsAny(run, `'"`) {
		display = "'" + display + "'"
	}
	if strings.HasPrefix(run, "go run ./cmd/openai ") {
		suffix += " Run this from the CLI repository root."
	}
	return prefix + display + suffix
}

func recoveryHelpCommand(command *cli.Command, topic string) string {
	if !ShellSafeCommandPath(command) {
		return ""
	}
	shell := terminal.ParentShell(context.Background())
	native := RecoveryInvocation(command.Root(), shell)
	if native == "" {
		return ""
	}
	return strings.TrimSpace(native + " help " + shellHelpTopic(topic, shell))
}

func recoveryCommandVisible(command *cli.Command) bool {
	compatibility, _ := command.Metadata["command-compatibility-alias"].(bool)
	return command.Name != "help" && (!command.Hidden || compatibility)
}

// DisplayInvocation escapes local help metadata for display, using openai when
// the invocation has not been configured. It never reads API response data.
func DisplayInvocation(root *cli.Command) string {
	invocation, _ := root.Metadata["help-invocation"].(string)
	if invocation == "" {
		return "openai"
	}
	return readable.Text(invocation)
}
