package admin

import (
	"github.com/openai/openai-cli/internal/commands"
	"github.com/urfave/cli/v3"
)

// IsCredentialWrite selects writes that can issue, change, or revoke a credential.
// Use the generated resource identity so nested and compatibility routes agree.
func IsCredentialWrite(command *cli.Command) bool {
	switch commands.ResourceName(command) {
	case "admin:organization:admin-api-keys", "admin:organization:projects:service-accounts":
		return command.Name == "create" || command.Name == "delete"
	case "admin:organization:projects:service-accounts:api-keys":
		return command.Name == "create"
	case "admin:organization:projects:api-keys":
		return command.Name == "update" || command.Name == "delete"
	}
	return false
}
