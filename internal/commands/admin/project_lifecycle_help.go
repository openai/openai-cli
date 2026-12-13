package admin

import (
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/urfave/cli/v3"
)

// ConfigureProjectLifecycle decorates canonical commands before assembly clones their routes.
func ConfigureProjectLifecycle(root *cli.Command, policy Options) {
	projects := root.Command("admin:organization:projects")
	if projects == nil {
		return
	}
	for name, content := range map[string]clihelp.Content{
		"create": {
			Description: "Use --residency only with a configuration your organization can access.\n" +
				"--geography is deprecated. Do not combine it with --residency.\n" +
				"After an interrupted request, check the project list before creating again.",
			Examples: []clihelp.Example{{Description: "Create a project:", Command: `admin projects create --name "Demo"`}},
		},
		"update": {
			Description: "Use the returned name and status to confirm the change.\n" +
				"After an interrupted request, retrieve the project before retrying.\n" +
				"Residency belongs to project creation. Key policy is a separate setting.",
			Examples: []clihelp.Example{{Description: "Rename a project:", Command: `admin projects update --project-id proj_demo --name "Renamed"`}},
		},
	} {
		if command := projects.Command(name); command != nil {
			if command.Metadata == nil {
				command.Metadata = map[string]any{}
			}
			command.Metadata["help-content"] = content
			command.CustomHelpTemplate = ""
		}
	}
	configureRemovalPreview(projects.Command("archive"), policy, clihelp.Content{
		Description: "Archive is not a delete operation.\n" +
			"After an interrupted request, retrieve the project to check its status.\n" +
			"Use list --include-archived to include archived projects.",
		Examples: []clihelp.Example{{Description: "Preview before archiving:", Command: "admin projects archive --project-id proj_demo --dry-run"}},
	})
	if users := root.Command("admin:organization:projects:users"); users != nil {
		configureRemovalPreview(users.Command("delete"), policy, clihelp.Content{
			Description: "Remove direct project membership. The user stays in the organization and may retain access through groups.",
			Examples:    []clihelp.Example{{Description: "Preview member removal:", Command: "admin projects users delete --project-id proj_demo --user-id user_demo --dry-run"}},
		})
	}
}
