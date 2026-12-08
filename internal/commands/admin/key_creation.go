package admin

import (
	"context"
	"io"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

const (
	adminKeysResource       = "admin:organization:admin-api-keys"
	serviceAccountsResource = "admin:organization:projects:service-accounts"
	serviceKeysResource     = serviceAccountsResource + ":api-keys"
)

// Use the same delivery contract for all three operations. Keep their request
// paths, response shapes and recovery instructions separate.
type keyCreation struct {
	resource, operation, keyKind, label, help, recovery string
}

var keyCreations = []keyCreation{
	{adminKeysResource, "admin.admin-api-keys.create", "admin_api_key", "Admin key",
		"openai admin admin-api-keys create --help", "Check openai admin admin-api-keys list before retrying."},
	{serviceAccountsResource, "projects.service-accounts.create", "project_api_key", "service account key",
		"openai projects service-accounts create --help", "Check openai projects service-accounts list --project-id PROJECT_ID before retrying."},
	{serviceKeysResource, "projects.service-accounts.api-keys.create", "project_api_key", "service account key",
		"openai projects service-accounts api-keys create --help", "Check openai projects api-keys list --project-id PROJECT_ID before retrying."},
}

// The service account request can succeed without issuing a key. Describe
// the requested resource separately from the secret we deliver.
func (creation keyCreation) requestLabel() string {
	if creation.resource == serviceAccountsResource {
		return "service account"
	}
	return creation.label
}

func (creation keyCreation) actionLabel() string {
	label := creation.requestLabel()
	return strings.ToUpper(label[:1]) + label[1:] + " creation"
}

func (creation keyCreation) unknownMessage() string {
	switch creation.resource {
	case adminKeysResource:
		return "The CLI could not confirm whether the API created an Admin key."
	case serviceAccountsResource:
		return "The CLI could not confirm whether the API created the service account."
	default:
		return "The CLI could not confirm whether the API created a service account key."
	}
}

// RegisterAdminKeyCreate installs the delivery policy before compatibility routes are cloned.
func RegisterAdminKeyCreate(root *cli.Command, policy Options) {
	for _, creation := range keyCreations {
		group := root.Command(creation.resource)
		if group == nil || group.Command("create") == nil {
			continue
		}
		create := group.Command("create")
		usage := "Save to a new private file or to redirected stdout with explicit JSON or JSONL. Required."
		if creation.resource != adminKeysResource {
			usage = "Save the full key response to a new private file or redirected stdout with explicit JSON or JSONL."
			example := "projects service-accounts api-keys create --project-id proj_example --service-account-id user_example --scope api.all.read --expires-in-seconds 86400"
			if creation.resource == serviceAccountsResource {
				example = "projects service-accounts create --project-id proj_example --name reports --expires-in-seconds 86400"
			}
			if create.Metadata == nil {
				create.Metadata = map[string]any{}
			}
			create.Metadata["help-content"] = clihelp.Content{
				Description: "Create a private directory first. Use --secret-output with a new file inside it. Pipes and explicit machine formats can expose the key.",
				Examples:    []clihelp.Example{{Description: "Save the one-time key response.", Command: example + " --secret-output ./private/key.json"}},
			}
			create.CustomHelpTemplate = ""
		}
		create.Flags = append(create.Flags, &cli.StringFlag{Name: "secret-output", Usage: usage})
		generated := create.Action
		create.Action = func(ctx context.Context, cmd *cli.Command) error {
			if !creation.protected(cmd) {
				return generated(ctx, cmd)
			}
			return creation.run(ctx, cmd, policy)
		}
	}
}

// IsProtectedKeyCreate selects the no-redirect and sanitized-output policy.
func IsProtectedKeyCreate(cmd *cli.Command) bool {
	if cmd == nil || cmd.Name != "create" {
		return false
	}
	resource := commands.ResourceName(cmd)
	for _, creation := range keyCreations {
		if creation.resource == resource {
			return creation.protected(cmd)
		}
	}
	return false
}

func (creation keyCreation) protected(cmd *cli.Command) bool {
	if creation.resource == adminKeysResource || cmd.IsSet("secret-output") {
		return true
	}
	// Preserve pipes and machine formats. Explicit text still needs private delivery on a terminal.
	root := cmd.Root()
	if root.Bool("raw-output") || root.String("transform") != "" ||
		root.IsSet("format") && !strings.EqualFold(root.String("format"), "auto") && !strings.EqualFold(root.String("format"), "text") {
		return false
	}
	return terminal.IsWriterTerminal(keyOutputWriter(root)) || clihelp.IsTerminalFile(keyOutputWriter(root))
}

func keyOutputWriter(root *cli.Command) io.Writer {
	if root.Writer == nil {
		return os.Stdout
	}
	return root.Writer
}

// Match the generated actions' positional path parameters before preparing input.
func (creation keyCreation) bindPath(cmd *cli.Command) bool {
	args := cmd.Args().Slice()
	if creation.resource != adminKeysResource {
		for _, name := range []string{"project-id", "service-account-id"} {
			if name == "service-account-id" && creation.resource != serviceKeysResource {
				break
			}
			if !cmd.IsSet(name) && len(args) > 0 {
				if err := cmd.Set(name, args[0]); err != nil {
					return false
				}
				args = args[1:]
			}
		}
	}
	return len(args) == 0
}

func (creation keyCreation) send(ctx context.Context, cmd *cli.Command, client openai.Client, options []option.RequestOption) error {
	var err error
	switch creation.resource {
	case serviceAccountsResource:
		_, err = client.Admin.Organization.Projects.ServiceAccounts.New(ctx, cmd.String("project-id"), openai.AdminOrganizationProjectServiceAccountNewParams{}, options...)
	case serviceKeysResource:
		_, err = client.Admin.Organization.Projects.ServiceAccounts.APIKeys.New(ctx, cmd.String("project-id"), cmd.String("service-account-id"), openai.AdminOrganizationProjectServiceAccountAPIKeyNewParams{}, options...)
	default:
		_, err = client.Admin.Organization.AdminAPIKeys.New(ctx, openai.AdminOrganizationAdminAPIKeyNewParams{}, options...)
	}
	return err
}
