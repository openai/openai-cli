package clihelp

import (
	"context"

	"github.com/urfave/cli/v3"
)

const permissionsHelp = `Check access for a denied API operation

1. CHECK THE ENDPOINT
   Check --base-url or OPENAI_BASE_URL. For a custom endpoint, ask its
   administrator which credential and permission the operation requires.

2. CHECK THE CREDENTIAL AND PROJECT
   For OpenAI project requests, check --api-key or OPENAI_API_KEY.
   Organization administration uses --admin-api-key or OPENAI_ADMIN_KEY.
   Match --organization and --project to the intended organization and project.
   Check any Authorization or OpenAI-Project overrides supplied through --header.

3. CHECK THE REQUIRED PERMISSION
   Check the key's permissions and the acting user's or service account's role.
   If the error names a missing permission, ask an owner for that permission.
   Check access before repeating the operation.`

func permissionsGuide() *cli.Command {
	return &cli.Command{
		Name: "permissions", Usage: "Check credentials, project access, and permissions", HideHelpCommand: true,
		Metadata:           map[string]any{"help-guide": true},
		CustomHelpTemplate: permissionsHelp,
		Action: func(_ context.Context, command *cli.Command) error {
			if command.Args().Present() {
				return cli.Exit("Permission help takes no additional arguments.", 3)
			}
			cli.HelpPrinter(command.Root().Writer, permissionsHelp, command)
			return nil
		},
	}
}
