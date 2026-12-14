package app

import (
	"context"
	"strings"

	localcommands "github.com/openai/openai-cli/internal/commands"
	transformers "github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

type keyInventoryScopeKey struct{}

var errMalformedKeyInventoryRecord = &localcommands.LocalError{
	Message: "The API returned a malformed record in the key inventory list. Output may be incomplete.\nRetry this read command.",
}

// Decorate actions after list setup and before subgroup and task commands clone
// them. Both the list viewer and generated output share the selected scope.
func configureKeyInventory(root *cli.Command) {
	for _, name := range []string{"admin:organization:admin-api-keys", "admin:organization:projects:api-keys", "admin:organization:projects:service-accounts"} {
		resource := root.Command(name)
		if resource == nil {
			continue
		}
		for _, method := range []string{"list", "retrieve"} {
			command := resource.Command(method)
			if command == nil {
				continue
			}
			command.Description += "\n\nDetailed readable inventory preserves returned metadata and shows known timestamps in local time.\nMissing fields remain absent; null last-used values do not establish that a key was never used.\nUse --format json for full API data, including Unix timestamps. Creation commands retain their one-time secret responses."
			if name == "admin:organization:admin-api-keys" {
				command.Description += "\nThis command reads the organization Admin API keys endpoint."
				if method == "list" {
					command.Description += "\nThe terminal table shows names, owners, masked keys, and complete key IDs. Choose --format text for details."
					command.Usage = "List keys returned by the organization Admin API keys endpoint."
				}
			} else if name == "admin:organization:projects:api-keys" {
				command.Description += "\nOwner project access describes the owner's access, not key validity."
				if method == "list" {
					command.Description += "\nThe terminal table shows names, owners, masked keys, and complete key IDs. Choose --format text for details."
					command.Description += "\nKEY STATUS shows whether the key is active. A dash means the API omitted the status."
					command.Description += "\nUse --owner-project-access any to include keys whose owners have lost project access. This does not filter by key status."
					for _, field := range command.Flags {
						if flag, ok := field.(*requestflag.Flag[string]); ok && flag.Name == "owner-project-access" {
							flag.Usage = "Filter by the owner's project access. Use active for owners with access, inactive for owners without access, or any for both."
						}
					}
				}
			} else {
				command.Description += "\nA service-account role describes membership, not credential validity."
			}
			next := command.Action
			command.Action = func(ctx context.Context, command *cli.Command) error {
				// Generated actions resolve positional path parameters after this
				// wrapper. Read the selected command when output actually starts.
				return next(context.WithValue(ctx, keyInventoryScopeKey{}, func() string { return command.String("project-id") }), command)
			}
		}
	}
}

func keyInventoryScope(opts ShowJSONOpts) (string, string) {
	resource := transformers.KeyInventoryResource(transformers.Route{Operation: opts.Operation, OutputKind: opts.OutputKind})
	project := ""
	if opts.Context != nil {
		if scope, ok := opts.Context.Value(keyInventoryScopeKey{}).(func() string); ok {
			project = readable.InlineText(scope())
		}
	}
	if project == "" {
		project = "selected project"
	}
	switch resource {
	case "admin.organization.admin_api_keys":
		return "API key", "organization Admin-key endpoint"
	case "admin.organization.projects.api_keys":
		return "Project API key", project
	case "admin.organization.projects.service_accounts":
		return "Service account", project
	}
	return "", ""
}

// The shared empty-list boundary calls this only after checking iterator errors.
func keyInventoryEmptyMessage(opts ShowJSONOpts) string {
	if opts.OutputKind != OutputPageItem || opts.Transform != "" || opts.RawOutput {
		return ""
	}
	kind, scope := keyInventoryScope(opts)
	if kind == "" {
		return ""
	}
	if kind == "API key" {
		return "No keys returned by the organization Admin-key endpoint."
	}
	return "No " + strings.ReplaceAll(strings.ToLower(kind), "api", "API") + "s returned for " + scope + "."
}
