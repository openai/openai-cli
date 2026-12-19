package admin

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/urfave/cli/v3"
)

type organizationSettingsRequest func(context.Context, *cli.Command, string, string, map[string]any) error

// RegisterOrganizationSettings adds any organization settings commands missing from the generated CLI.
func RegisterOrganizationSettings(root *cli.Command, request organizationSettingsRequest) {
	if logs := root.Command("admin:organization:audit-logs"); logs != nil && logs.Command("status") == nil {
		logs.Commands = append(logs.Commands, &cli.Command{
			Name: "status", Usage: "Check whether the organization has enabled audit log collection without listing events.",
			HideHelpCommand: true,
			Action: func(ctx context.Context, command *cli.Command) error {
				if command.Args().Present() {
					return &localcommands.LocalError{Message: "This command takes no positional arguments."}
				}
				return request(ctx, command, http.MethodGet, "organization/audit_log_settings", nil)
			},
		})
	}
	registerOrganizationSetting(root, request, "admin:organization", "organization", "organization profile", []cli.Flag{
		&cli.StringFlag{Name: "title", Usage: "Organization display name", OnlyOnce: true},
		&cli.StringFlag{Name: "description", Usage: "Organization description. Use an empty string to clear it.", OnlyOnce: true},
	}, organizationProfileBody)
	registerOrganizationSetting(root, request, "admin:organization:service-tier-settings", "organization/service_tier_settings", "organization service tier settings", []cli.Flag{
		&cli.StringSliceFlag{Name: "enabled-tiers", Usage: "Use all, a list of flex, fast, and ultrafast, or an empty string to allow only Standard."},
	}, organizationServiceTierBody)
	registerOrganizationSetting(root, request, "admin:organization:api-key-settings", "organization/api_key_settings", "organization API key settings", []cli.Flag{
		&cli.BoolFlag{Name: "user-owned-project-keys-allowed", Usage: "Allow users to create project API keys they own", OnlyOnce: true},
		&cli.BoolFlag{Name: "service-account-keys-allowed", Usage: "Allow creation of service account API keys", OnlyOnce: true},
	}, organizationAPIKeySettingsBody)
}

func registerOrganizationSetting(root *cli.Command, request organizationSettingsRequest, name, path, label string, flags []cli.Flag, updateBody func(*cli.Command) (map[string]any, error)) {
	if root.Command(name) != nil {
		return
	}
	root.Commands = append(root.Commands, &cli.Command{
		Name: name, Usage: "Manage " + label, Category: "API RESOURCE", Suggest: true, HideHelpCommand: true,
		Commands: []*cli.Command{
			{
				Name: "retrieve", Usage: "Retrieve " + label, HideHelpCommand: true,
				Action: func(ctx context.Context, command *cli.Command) error {
					if command.Args().Present() {
						return &localcommands.LocalError{Message: "This command takes no positional arguments."}
					}
					return request(ctx, command, http.MethodGet, path, nil)
				},
			},
			{
				Name: "update", Usage: "Update " + label, Flags: flags, HideHelpCommand: true,
				Action: func(ctx context.Context, command *cli.Command) error {
					if command.Args().Present() {
						return &localcommands.LocalError{Message: "This command takes no positional arguments."}
					}
					body, err := updateBody(command)
					if err != nil {
						return err
					}
					return request(ctx, command, http.MethodPost, path, body)
				},
			},
		},
	})
}

func organizationProfileBody(command *cli.Command) (map[string]any, error) {
	body := make(map[string]any)
	if command.IsSet("title") {
		title := command.String("title")
		if strings.TrimSpace(title) == "" || utf8.RuneCountInString(title) > 96 {
			return nil, &localcommands.LocalError{Message: "--title must contain 1 to 96 characters and at least one non-whitespace character."}
		}
		body["title"] = title
	}
	if command.IsSet("description") {
		body["description"] = command.String("description")
	}
	if len(body) == 0 {
		return nil, &localcommands.LocalError{Message: "Specify --title or --description."}
	}
	return body, nil
}

func organizationServiceTierBody(command *cli.Command) (map[string]any, error) {
	if !command.IsSet("enabled-tiers") {
		return nil, &localcommands.LocalError{Message: "Specify --enabled-tiers."}
	}
	values := command.StringSlice("enabled-tiers")
	if len(values) == 1 && values[0] == "all" {
		return map[string]any{"enabled_tiers": "all"}, nil
	}
	if len(values) == 0 || (len(values) == 1 && values[0] == "") {
		return map[string]any{"enabled_tiers": []string{}}, nil
	}
	for _, value := range values {
		if !slices.Contains([]string{"flex", "fast", "ultrafast"}, value) {
			return nil, &localcommands.LocalError{Message: "--enabled-tiers must be all, an empty string, or a list of flex, fast, and ultrafast."}
		}
	}
	return map[string]any{"enabled_tiers": values}, nil
}

func organizationAPIKeySettingsBody(command *cli.Command) (map[string]any, error) {
	creation := make(map[string]any)
	for _, policy := range []struct{ flag, field string }{
		{"user-owned-project-keys-allowed", "user_owned_project_keys"},
		{"service-account-keys-allowed", "service_account_keys"},
	} {
		if command.IsSet(policy.flag) {
			creation[policy.field] = map[string]bool{"allowed": command.Bool(policy.flag)}
		}
	}
	if len(creation) == 0 {
		return nil, &localcommands.LocalError{Message: "Specify --user-owned-project-keys-allowed or --service-account-keys-allowed."}
	}
	return map[string]any{"creation": creation}, nil
}
