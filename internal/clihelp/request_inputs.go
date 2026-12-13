package clihelp

import (
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

// Match only explicit command-line inputs. Help must not inspect values, read
// stdin or open request files. A complete set of flags does not validate a request.
func remainingInputs(command *cli.Command) []requiredInput {
	meta := command.Root().Metadata
	if meta["help-selected-command"] != command || command.Args() == nil {
		return nil
	}
	explicit, _ := meta["help-supplied-flags"].(map[cli.Flag]bool)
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
	for _, flag := range positionalHelpFlags(command, flags) {
		if operands > 0 && !supplied[flag] {
			supplied[flag] = true
			operands--
		}
	}
	if operands > 0 {
		return nil
	}
	inputs := requiredInputs(flags)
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
