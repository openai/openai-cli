package app

import (
	"slices"
	"strconv"
	"strings"

	audiocommands "github.com/openai/openai-cli/internal/commands/audio"
	"github.com/urfave/cli/v3"
)

// Classify local routes before launching the optional setup worker.
// Read declarations without running parser callbacks or retaining the command tree.
func skipFirstRunSetup(root *cli.Command, args []string) bool {
	if root == nil || len(args) < 2 {
		return false
	}
	auth, audio, profile := root.Command("auth"), root.Command("audio"), root.Command("profile")
	doctor, schema := root.Command("doctor"), root.Command("schema")
	// Help normalization resolves legacy switches and operands after "--".
	// Use its selected command for local help and keep the ordinary audio policy.
	if selected, ok := root.Metadata["help-selected-command"].(*cli.Command); ok {
		for _, group := range []*cli.Command{auth, profile, doctor, schema} {
			if group != nil && selected != nil && (selected == group || group.Command(selected.Name) == selected) {
				return true
			}
		}
		auth, profile, doctor, schema = nil, nil, nil, nil
	}
	if auth == nil && audio == nil && profile == nil && doctor == nil && schema == nil {
		return false
	}
	current := root
	lineage := []*cli.Command{root}
	var helpLineage []*cli.Command
	var invalidBool bool
	flags, help := firstRunParsesFlags(current), false
	for index := 1; index < len(args); index++ {
		arg := args[index]
		if flags && strings.TrimSpace(arg) == "--" {
			flags = false
			continue
		}
		if flags && strings.HasPrefix(strings.TrimSpace(arg), "-") {
			token := strings.TrimPrefix(strings.TrimSpace(arg), "-")
			token = strings.TrimPrefix(token, "-")
			name, value, assigned := strings.Cut(token, "=")
			owners := lineage
			if helpLineage != nil {
				owners = helpLineage
			}
			flag := firstRunFlag(owners, name)
			shape, ok := flag.(interface{ TakesValue() bool })
			if !ok {
				return false
			}
			if shape.TakesValue() {
				if !assigned {
					index++
					if index >= len(args) {
						return false
					}
				}
			} else if assigned && value != "" {
				if _, err := strconv.ParseBool(value); err != nil {
					invalidBool = true
				}
			}
			continue
		}
		if arg == "help" && !help {
			help = true
			if declared := root.Command("help"); declared != nil {
				helpLineage = []*cli.Command{root, declared}
				flags = firstRunParsesFlags(declared)
			} else {
				flags = firstRunParsesFlags(current)
			}
			continue
		}
		child := current.Command(arg)
		if child == nil {
			return false
		}
		// Skip setup even when a boolean flag has an invalid value.
		if current == root && (child == auth || child == profile || child == doctor || child == schema) {
			return true
		}
		if invalidBool || (current == root && child != audio) {
			return false
		}
		if current == audio {
			return child.Metadata[audiocommands.LocalMetadata] == true
		}
		current = child
		lineage = append(lineage, child)
		// Each dispatched command starts its own parser, including after '--'.
		if !help {
			flags = firstRunParsesFlags(child)
		}
	}
	return false
}

func firstRunParsesFlags(command *cli.Command) bool {
	return !command.SkipFlagParsing && (command.StopOnNthArg == nil || *command.StopOnNthArg != 0)
}

func firstRunDeclaredFlags(command *cli.Command) []cli.Flag {
	flags := append([]cli.Flag(nil), command.Flags...)
	for _, group := range command.MutuallyExclusiveFlags {
		for _, alternatives := range group.Flags {
			flags = append(flags, alternatives...)
		}
	}
	// The CLI adds its declared help flag during startup. Read its metadata
	// without running setupCommandGraph or mutating these command declarations.
	if !command.HideHelp && cli.HelpFlag != nil {
		flags = append(flags, cli.HelpFlag)
	}
	return flags
}

func firstRunFlag(lineage []*cli.Command, name string) cli.Flag {
	local := firstRunDeclaredFlags(lineage[len(lineage)-1])
	for _, flag := range local {
		if flag != nil && slices.Contains(flag.Names(), name) {
			return flag
		}
	}
	// The parser adds the version flag only at the root, and only if all
	// its names are free. Account for it before first-run setup can write.
	root := lineage[0]
	if len(lineage) == 1 && root.Version != "" && !root.HideVersion && cli.VersionFlag != nil {
		names := cli.VersionFlag.Names()
		if slices.Contains(names, name) && !firstRunFlagShadowed(local, names) {
			return cli.VersionFlag
		}
	}
	for index := len(lineage) - 2; index >= 0; index-- {
		for _, flag := range firstRunDeclaredFlags(lineage[index]) {
			persistent, ok := flag.(cli.LocalFlag)
			if !ok || persistent.IsLocal() {
				continue
			}
			names := flag.Names()
			if !slices.Contains(names, name) {
				continue
			}
			if !firstRunFlagShadowed(local, names) {
				return flag
			}
		}
	}
	return nil
}

// A collision on any alias suppresses the entire flag.
func firstRunFlagShadowed(local []cli.Flag, names []string) bool {
	for _, current := range local {
		if current == nil {
			continue
		}
		for _, alias := range current.Names() {
			if slices.Contains(names, alias) {
				return true
			}
		}
	}
	return false
}
