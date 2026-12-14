package clihelp

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

type commandInputs struct {
	command *cli.Command
	flags   map[cli.Flag]bool
}

// WriteRequiredInputHelp uses the validator's list after merging request data.
// A parser error occurs before that merge, so only the command line is known.
func WriteRequiredInputHelp(ctx context.Context, command *cli.Command, failure error, out io.Writer) error {
	if command.Metadata != nil {
		var missing *request.MissingRequiredFlagsError
		var remaining []requiredInput
		if errors.As(failure, &missing) {
			inputs := requiredInputs(command.VisibleFlags())
			remaining = slices.DeleteFunc(inputs, func(input requiredInput) bool {
				return !slices.Contains(missing.Names, input.flag.Names()[0])
			})
			if len(remaining) == len(inputs) || len(remaining) != len(missing.Names) {
				remaining = nil
			}
		} else {
			remaining = remainingCommandLineInputs(command)
		}
		command.Metadata["help-remaining-inputs"] = remaining
		defer delete(command.Metadata, "help-remaining-inputs")
	}
	return WriteCommandHelp(ctx, command, out)
}

func remainingInputs(command *cli.Command) []requiredInput {
	if command.Root().Metadata["help-selected-command"] == command {
		return remainingCommandLineInputs(command)
	}
	remaining, _ := command.Metadata["help-remaining-inputs"].([]requiredInput)
	return remaining
}

// Match only explicit command-line inputs. Help must not inspect values, read
// stdin or open request files. A complete set of flags does not validate a request.
func remainingCommandLineInputs(command *cli.Command) []requiredInput {
	current, _ := command.Root().Metadata["help-inputs"].(commandInputs)
	if current.command != command || command.Args() == nil {
		return nil
	}
	explicit := current.flags
	if (len(explicit) == 0 && command.NArg() == 0) || explicit[request.RequestFileFlag(command)] {
		return nil
	}
	supplied := make(map[cli.Flag]bool)
	for flag := range explicit {
		if alt, ok := flag.(structuredOption); ok {
			flag = alt.StructuredTarget()
		}
		if inner, ok := flag.(requestflag.HasOuterFlag); ok {
			flag = inner.GetOuterFlag()
		}
		supplied[flag] = true
	}
	// Generated handlers assign operands to the first unset path parameters,
	// even when an explicit path flag appears after an operand.
	flags := command.VisibleFlags()
	operands := command.NArg()
	inputs := requiredInputs(flags)
	for _, input := range inputs {
		alt := PathAlternative(command, input.flag.Names()[0])
		if alt != "" && explicit[declaredFlag(command, alt)] {
			if operands > 0 || supplied[input.flag] {
				return nil
			}
			supplied[input.flag] = true
		}
	}
	for _, flag := range positionalHelpFlags(command, flags) {
		if operands > 0 && !supplied[flag] {
			supplied[flag] = true
			operands--
		}
	}
	if operands > 0 {
		return nil
	}
	remaining := slices.DeleteFunc(inputs, func(input requiredInput) bool { return supplied[input.flag] })
	// Keep the reference intact unless the command is partially filled in.
	if len(remaining) == len(inputs) {
		return nil
	}
	return remaining
}

// DescribeRequestInputs annotates generated handlers before handwritten commands
// and aliases are installed. Generated handlers consume URL path inputs in declaration order;
// a handwritten flag's URL location alone does not establish positional syntax.
func DescribeRequestInputs(root *cli.Command) {
	for _, resource := range root.Commands {
		if resource.Category != "API RESOURCE" {
			continue
		}
		for _, command := range resource.Commands {
			if command.Action == nil {
				continue
			}
			var positional []string
			var descriptions []FlagUsage
			for _, flag := range command.Flags {
				path, ok := flag.(interface{ GetPathParam() string })
				if !ok || path.GetPathParam() == "" || len(flag.Names()) == 0 {
					continue
				}
				name := flag.Names()[0]
				positional = append(positional, name)
				if doc, ok := flag.(cli.DocGenerationFlag); ok && strings.TrimSpace(doc.GetUsage()) == "" {
					descriptions = append(descriptions, FlagUsage{
						Owner: command, Names: []string{name}, Usage: pathInputDescription(path.GetPathParam()),
					})
				}
			}
			if len(positional) == 0 {
				continue
			}
			if command.Metadata == nil {
				command.Metadata = map[string]any{}
			}
			command.Metadata["help-positional-flags"] = positional
			command.Metadata["help-flag-usages"] = descriptions
		}
	}
}

func pathInputDescription(parameter string) string {
	switch parameter {
	case "id":
		return "Resource ID."
	case "model":
		return "Model ID. Use models list to find available model IDs."
	case "version":
		return "Version identifier."
	default:
		return "ID of the " + strings.ReplaceAll(strings.TrimSuffix(parameter, "_id"), "_", " ") + "."
	}
}
