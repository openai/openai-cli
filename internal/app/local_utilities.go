package app

import (
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/audio"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/urfave/cli/v3"
)

// IsLocalUtilityCommand identifies a registered utility after root flag parsing.
// Request values and unregistered command names never select the local path.
func IsLocalUtilityCommand(command *cli.Command) bool {
	if audio.IsLocalCommand(command) || images.IsHistoryCommand(command) {
		return true
	}
	root := command.Root()
	selected := root.Command(root.Args().First())
	if selected != nil && (selected.Name == "auth" || selected.Name == "schema") {
		if leaf := selected.Command(selected.Args().First()); leaf != nil {
			selected = leaf
		}
	}
	return selected != nil && selected.Metadata[localcommands.LocalUtilityMetadata] == true
}
