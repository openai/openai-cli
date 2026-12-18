package clihelp

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

// Synopses use declarations, never parsed values. Handwritten commands can keep
// an explicit UsageText. Verified positional aliases use help-positional-flags.
func commandSynopsis(command *cli.Command, name, invocation string, width int) string {
	style := commandHelpStyle(command)
	if command.UsageText != "" {
		var out strings.Builder
		for _, line := range strings.Split(command.UsageText, "\n") {
			if suffix, found := strings.CutPrefix(line, "openai "); found {
				line = invocation + " " + suffix
				if args, ok := strings.CutPrefix(line, name+" "); ok && 2+ansi.StringWidth(line) > width {
					// Authored synopses group optional arguments in brackets.
					// Keep each choice together and the launcher outside the split.
					parts := strings.Split(args, " [")
					for i, part := range parts {
						if i > 0 {
							part = "[" + part
						}
						parts[i] = style.render(style.value, part)
					}
					out.WriteString(style.synopsis(style.render(style.title, name), parts, width))
					continue
				}
				title := invocation
				if line == name || strings.HasPrefix(line, name+" ") {
					title = name
				}
				line = style.render(style.title, title) + style.render(style.value, strings.TrimPrefix(line, title))
			}
			out.WriteString("  " + line + "\n")
		}
		return out.String()
	}
	var arguments []string
	var groups, actions bool
	for _, child := range VisibleCommands(command) {
		if commandGroup(child) {
			groups = true
		} else {
			actions = true
		}
	}
	switch {
	case groups && actions:
		arguments = append(arguments, style.render(style.value, "GROUP")+" | "+style.render(style.value, "COMMAND"))
	case groups:
		arguments = append(arguments, style.render(style.value, "GROUP"))
	case actions:
		arguments = append(arguments, style.render(style.value, "COMMAND"))
	}
	if optional, _ := command.Metadata["help-optional-command"].(bool); optional && len(arguments) > 0 {
		arguments[0] = "[" + arguments[0] + "]"
	}
	flags := commandHelpFlags(command)
	positionals := positionalHelpFlags(command, flags)
	for _, flag := range positionals {
		label := commandFlagValueLabel(command, flag)
		arguments = append(arguments, "["+style.render(style.value, label)+" | "+synopsisFlag(command, flag)+"]")
	}
	if command.ArgsUsage != "" {
		arguments = append(arguments, style.render(style.value, command.ArgsUsage))
	}
	var localFlags, requiredFlags []cli.Flag
	for _, flag := range flags {
		if slices.Contains(positionals, flag) || len(flag.Names()) == 0 {
			continue
		}
		if inner, ok := flag.(interface{ GetOuterFlag() cli.Flag }); ok && slices.Contains(flags, inner.GetOuterFlag()) {
			// The parent value covers these nested fields in the synopsis.
			// FLAGS still documents every visible nested field separately.
			continue
		}
		localFlags = append(localFlags, flag)
		if isRequired(flag) {
			requiredFlags = append(requiredFlags, flag)
		}
	}
	// List up to four optional flags inline. Longer lists belong in FLAGS
	// so the synopsis keeps required inputs visible at every terminal width.
	const maxOptionalFlags = 4
	compact := len(localFlags)-len(requiredFlags) > maxOptionalFlags
	if compact {
		localFlags = requiredFlags
	}
	for _, flag := range localFlags {
		argument := synopsisFlag(command, flag)
		required, _ := flag.(cli.RequiredFlag)
		if required == nil || !required.IsRequired() {
			argument = "[" + argument + "]"
		}
		if multi, ok := flag.(cli.DocGenerationMultiValueFlag); ok && multi.IsMultiValueFlag() {
			argument += "..."
		}
		arguments = append(arguments, argument)
	}
	if compact {
		arguments = append(arguments, "["+style.render(style.value, "FLAGS")+"]")
	} else if fullReferenceRequested(command) && len(command.VisiblePersistentFlags()) > 0 {
		arguments = append(arguments, "["+style.render(style.value, "GLOBAL FLAG ...")+"]")
	}
	return style.synopsis(style.render(style.title, name), arguments, width)
}

// On a help page, the framework's own “show help” entry adds no information.
// The full reference still lists it alongside the other accepted options.
func commandHelpFlags(command *cli.Command) []cli.Flag {
	flags := command.VisibleFlags()
	if command == command.Root() || fullReferenceRequested(command) {
		return flags
	}
	if standard, ok := cli.HelpFlag.(*cli.BoolFlag); ok {
		for i, flag := range flags {
			if option, ok := flag.(*cli.BoolFlag); ok && option.Name == standard.Name && option.Usage == standard.Usage {
				return slices.Delete(slices.Clone(flags), i, i+1)
			}
		}
	}
	return flags
}

// Wrap complete arguments without splitting command names or quoted paths.
func (style helpStyle) synopsis(name string, arguments []string, width int) string {
	var out strings.Builder
	out.WriteString("  " + name)
	column := 2 + ansi.StringWidth(name)
	for _, argument := range arguments {
		if ansi.StringWidth(argument)+4 > width && strings.Contains(argument, " | ") {
			// Alternatives can wrap at the separator without splitting a flag,
			// placeholder, or quoted executable path.
			argument = strings.ReplaceAll(argument, " | ", "\n    | ")
		}
		if column+1+ansi.StringWidth(argument) > width {
			out.WriteString("\n    " + argument)
			column = 4 + ansi.StringWidth(argument)
		} else {
			out.WriteString(" " + argument)
			column += 1 + ansi.StringWidth(argument)
		}
		if last := strings.LastIndexByte(argument, '\n'); last >= 0 {
			column = ansi.StringWidth(argument[last+1:])
		}
	}
	out.WriteByte('\n')
	return out.String()
}

func synopsisFlag(command *cli.Command, flag cli.Flag) string {
	return commandHelpStyle(command).flag(optionSpelling(flag), commandFlagValueLabel(command, flag))
}

func optionSpelling(flag cli.Flag) string {
	name := flag.Names()[0]
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

func positionalHelpFlags(command *cli.Command, flags []cli.Flag) []cli.Flag {
	names, _ := command.Metadata["help-positional-flags"].([]string)
	var positionals []cli.Flag
	for _, name := range names {
		for _, flag := range flags {
			path, ok := flag.(interface{ GetPathParam() string })
			if ok && path.GetPathParam() != "" && len(flag.Names()) > 0 && flag.Names()[0] == name &&
				slices.Contains(command.Flags, flag) && !slices.Contains(positionals, flag) {
				positionals = append(positionals, flag)
			}
		}
	}
	return positionals
}

// PathAlternative names a flag that can supply a required path input.
func PathAlternative(command *cli.Command, name string) string {
	alternatives, _ := command.Metadata["help-path-alternative"].(map[string]string)
	return alternatives[name]
}

type structuredOption interface{ StructuredTarget() cli.Flag }

// A CLI-only option can be required without accepting a piped request field.
type requiredInput struct {
	flag        cli.Flag
	alternative string
	key         string
	request     bool
}

func requiredInputs(flags []cli.Flag) []requiredInput {
	alternatives := make(map[cli.Flag]string)
	for _, flag := range flags {
		if structured, ok := flag.(structuredOption); ok && len(flag.Names()) != 0 {
			alternatives[structured.StructuredTarget()] = optionSpelling(flag)
		}
	}
	var inputs []requiredInput
	for _, flag := range flags {
		if !isRequired(flag) || len(flag.Names()) == 0 {
			continue
		}
		item := requiredInput{flag: flag, alternative: alternatives[flag]}
		if input, ok := flag.(requestflag.InRequest); ok {
			for _, key := range []string{input.GetBodyPath(), input.GetPathParam(), input.GetQueryPath(), input.GetHeaderPath()} {
				if key != "" {
					item.key = key
					break
				}
			}
			item.request = item.key != "" || input.IsBodyRoot()
		}
		inputs = append(inputs, item)
	}
	return inputs
}

func inputLabels(command *cli.Command, inputs []requiredInput) (string, string, string) {
	var names, keys, flagOnly []string
	for _, input := range inputs {
		name := optionSpelling(input.flag)
		if input.alternative != "" {
			name += " or " + input.alternative
		} else if alt := PathAlternative(command, input.flag.Names()[0]); alt != "" {
			name += " or --" + alt
			flagOnly = append(flagOnly, "--"+alt)
		} else if !input.request {
			name = synopsisFlag(command, input.flag)
		}
		names = append(names, name)
		if input.key != "" && !slices.Contains(keys, input.key) {
			keys = append(keys, input.key)
		}
	}
	var keyNote, flagNote string
	if len(keys) != 0 {
		keyNote = "JSON/YAML keys: " + strings.Join(keys, ", ") + "."
	}
	if len(flagOnly) != 0 {
		flagNote = "Pass " + strings.Join(flagOnly, ", ") + " as a flag only."
	}
	return strings.Join(names, ", "), keyNote, flagNote
}

func synopsisInputNote(command *cli.Command) string {
	inputs := requiredInputs(command.VisibleFlags())
	inputs = slices.DeleteFunc(inputs, func(input requiredInput) bool { return !input.request })
	if len(inputs) == 0 {
		return ""
	}
	names, keys, flagNote := inputLabels(command, inputs)
	if flagNote == "" {
		flagNote = "Supply them through flags or piped JSON/YAML."
	}
	note := "Required request inputs: " + names + ". " + flagNote
	if len(positionalHelpFlags(command, command.VisibleFlags())) > 0 {
		note += " The shown positional arguments can replace their matching flags."
	}
	if keys != "" {
		note += " " + keys
	}
	return note
}
