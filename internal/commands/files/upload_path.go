package files

import (
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// ValidateUploadPath runs after flags override piped input and before file expansion.
// Both endpoints require a single file, even when its contents are empty.
func ValidateUploadPath(cmd *cli.Command, body map[string]any) error {
	var field string
	resource := localcommands.ResourceName(cmd)
	switch {
	case resource == "files" && (cmd.Name == fileUploadCommand || cmd.Name == "create"):
		field = "file"
	case resource == "uploads:parts" && cmd.Name == "create":
		field = "data"
	default:
		return nil
	}
	if path, ok := body[field].(request.FilePathValue); !ok || path == "" {
		return &localcommands.LocalError{Message: "Provide one file path with --" + field + " or use --" + field + " - to read stdin."}
	}
	return nil
}
