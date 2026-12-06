package commands

import (
	"slices"
	"strings"

	"github.com/urfave/cli/v3"
)

// RemoveRetiredAPIs runs before subgroup aliases and discovery indexes are built.
// Keep this product policy outside generated code so regeneration cannot restore
// APIs shut down in August–November 2026.
func RemoveRetiredAPIs(root *cli.Command) {
	root.Commands = slices.DeleteFunc(root.Commands, func(command *cli.Command) bool {
		for _, resource := range []string{"videos", "beta:assistants", "beta:threads", "evals"} {
			if command.Name == resource || strings.HasPrefix(command.Name, resource+":") {
				return true
			}
		}
		return false
	})
	// Agent Builder retirement alone does not establish ChatKit endpoint shutdown.
	// Leave ChatKit and file-purpose support intact without endpoint-specific evidence.
	for _, resource := range []string{"responses", "beta:responses", "realtime:calls"} {
		if group := root.Command(resource); group != nil {
			for _, command := range group.Commands {
				command.Flags = slices.DeleteFunc(command.Flags, func(flag cli.Flag) bool {
					for _, name := range flag.Names() {
						if name == "prompt" || strings.HasPrefix(name, "prompt.") {
							return true
						}
					}
					return false
				})
			}
		}
	}
}
