package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

type keyRotationStep struct {
	Instruction string `json:"instruction"`
	Command     string `json:"command,omitempty"`
}

func keyRotationCommand() *cli.Command {
	return &cli.Command{
		Name: "rotation-plan", Usage: "Preview how to replace a key safely. Makes no API requests.", HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "owner", Usage: "Key type: service-account, user, or admin", Required: true, OnlyOnce: true},
			&cli.StringFlag{Name: "project-id", Usage: "Project ID for a service account or user key", OnlyOnce: true},
			&cli.StringFlag{Name: "service-account-id", Usage: "Existing service account ID", OnlyOnce: true},
			&cli.StringFlag{Name: "key-id", Usage: "Old key ID, never the secret value", OnlyOnce: true},
		},
		Metadata: map[string]any{
			"completion-root-flag-values": map[string][]string{"format": {"auto", "text", "json"}},
			"help-content": clihelp.Content{
				Description: "Print a rotation checklist without contacting the API. Verify the replacement in your workload before retiring the old key.",
				Examples:    []clihelp.Example{{Description: "Plan a replacement for an existing service account.", Command: "org keys rotation-plan --owner service-account --project-id proj_example --service-account-id user_example"}},
			},
		},
		Action: runKeyRotationPlan,
	}
}

func runKeyRotationPlan(ctx context.Context, cmd *cli.Command) error {
	root := cmd.Root()
	owner := cmd.String("owner")
	if cmd.Args().Present() || (owner != "admin" && owner != "service-account" && owner != "user") {
		return &SetupError{message: "Set --owner to service-account, user, or admin.", code: 3}
	}
	if owner == "admin" && cmd.IsSet("project-id") || owner != "service-account" && cmd.IsSet("service-account-id") {
		return &SetupError{message: "Use --project-id for project keys and --service-account-id only for service accounts.", code: 3}
	}
	format := strings.ToLower(root.String("format"))
	if format != "" && format != "auto" && format != "text" && format != "json" || root.IsSet("transform") || root.IsSet("raw-output") {
		return &SetupError{message: "Choose --format text or json without --transform or --raw-output.", code: 3}
	}
	invocation, err := rotationInvocation(ctx, cmd)
	if err != nil {
		return err
	}
	steps := rotationSteps(cmd, invocation, owner)
	if format == "json" {
		return json.NewEncoder(root.Writer).Encode(struct {
			Owner string            `json:"owner"`
			Steps []keyRotationStep `json:"steps"`
		}{owner, steps})
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Key rotation · %s\nPreview only.\nReplace uppercase placeholders first.\n", owner)
	for i, step := range steps {
		b.WriteByte('\n')
		b.WriteString(clihelp.NumberedStep(cmd, i+1, step.Instruction))
		if step.Command != "" {
			fmt.Fprintf(&b, "   %s\n", step.Command)
		}
	}
	return writeAdminKeyOutput(root.Writer, []byte(b.String()))
}

// Use the same resolved organization and project as the SDK. Literal headers
// take precedence over flags, environment and saved profile values.
func rotationInvocation(ctx context.Context, cmd *cli.Command) (string, error) {
	root := cmd.Root()
	selection, configured := requestconfig.ConfiguredProjectContext(root)
	secrets := requestconfig.ConfiguredCredentials(root, os.LookupEnv)
	valid := func(id string) bool {
		return auditResourceID(id) && !strings.HasPrefix(id, "-") && !strings.HasPrefix(id, "~") && !containsConfiguredAdminCredential(id, secrets)
	}
	invalidID := &SetupError{message: "Use exact IDs without spaces or secret values.", code: 3}
	for _, name := range []string{"project-id", "service-account-id", "key-id"} {
		if cmd.IsSet(name) && !valid(cmd.String(name)) {
			return "", invalidID
		}
	}
	for _, field := range []requestconfig.ContextValue{selection.Organization, selection.Project} {
		if field.Value != "" && !valid(field.Value) {
			return "", invalidID
		}
	}
	// Never put arbitrary headers, custom endpoints or credential flags into a
	// copyable command. Dropping them could direct the write to another target.
	unsupported := &SetupError{message: "Cannot reproduce this request context safely. Plan with the default API and organization or project IDs.", code: 3}
	if !configured || root.String("base-url") != "" || os.Getenv("OPENAI_BASE_URL") != "" ||
		requestconfig.ExplicitRootFlag(root, "admin-api-key") || requestconfig.ExplicitRootFlag(root, "api-key") ||
		root.Metadata[requestconfig.MTLSHTTPClientMetadata] != nil {
		return "", unsupported
	}
	headers, err := requestconfig.Headers(root)
	if err != nil {
		return "", unsupported
	}
	for _, h := range []map[string][]string{headers, requestconfig.EnvironmentHeaders(os.Getenv("OPENAI_CUSTOM_HEADERS"))} {
		for name := range h {
			if name != "Openai-Organization" && name != "Openai-Project" {
				return "", unsupported
			}
		}
	}
	invocation := clihelp.RecoveryInvocation(root, terminal.ParentShell(ctx))
	if invocation == "" {
		return "", &SetupError{message: "Run the installed CLI directly to print copyable commands.", code: 3}
	}
	if selection.Profile != "" || root.IsSet("profile") {
		invocation += " --profile="
	}
	add := func(name string, field requestconfig.ContextValue) {
		if field.Value != "" {
			invocation += " --" + name + " " + field.Value
		} else if field.Source != "unset" {
			invocation += " --" + name + "="
		}
	}
	add("organization", selection.Organization)
	add("project", selection.Project)
	return invocation, nil
}

func rotationSteps(cmd *cli.Command, invocation, owner string) []keyRotationStep {
	var steps []keyRotationStep
	add := func(instruction, action string) {
		if action != "" {
			action = invocation + " " + action
		}
		steps = append(steps, keyRotationStep{Instruction: instruction, Command: action})
	}
	project, account, old := cmd.String("project-id"), cmd.String("service-account-id"), cmd.String("key-id")
	group, scope, keyFlag := "projects api-keys", " --project-id "+project, " --api-key-id "
	if owner == "admin" {
		group, scope, keyFlag = "admin admin-api-keys", "", " --key-id "
	} else if project == "" {
		add("Find the project ID.", "admin projects list")
		scope = " --project-id PROJECT_ID"
	}
	if old == "" {
		add("Identify the old key and its owner.", group+" list"+scope)
		old = "OLD_KEY_ID"
	}
	add("Check the old key ID, owner and available expiration metadata.", group+" retrieve"+scope+keyFlag+old+" --format json")
	policyCheck := "Verify scopes in Platform or trusted configuration. Stop if unknown."
	if owner != "admin" {
		policyCheck = "Verify scopes and spend limits in Platform or trusted configuration. Stop if unknown."
	}
	note := "Key metadata omits scopes. "
	if owner != "admin" {
		note += "Project spend limits may be absent. "
	}
	add(note+policyCheck, "")
	switch owner {
	case "service-account":
		if account == "" {
			add("Find the service account ID.", "projects service-accounts list"+scope)
			account = "SERVICE_ACCOUNT_ID"
		}
		add("Confirm the service account ID matches the old key's owner. Stop if it differs.", "projects service-accounts retrieve"+scope+" --service-account-id "+account)
		add("Create ./private with access limited to you. Set scopes, expiration and any required spend limit.",
			"projects service-accounts api-keys create"+scope+" --service-account-id "+account+" --scope REQUIRED_SCOPE --expires-in-seconds 86400 --secret-output ./private/replacement.json")
	case "admin":
		add("Use Platform for restricted permissions. This command cannot set scopes. Create ./private with access limited to you first.",
			"admin admin-api-keys create --name replacement --expires-in-seconds 86400 --secret-output ./private/replacement.json")
	case "user":
		add("Ask the key owner to create a replacement in Platform. The CLI cannot issue another user's key.", "")
	}
	add("Confirm the new key ID differs and the owner matches.", group+" retrieve"+scope+keyFlag+"NEW_KEY_ID --format json")
	add("Check the replacement separately. "+policyCheck, "")
	add("Deploy the replacement through your secret manager.", "")
	add("Verify each workload with only the replacement. Stop if any check fails.", "")
	add("Optional after verification only. Review how to revoke the old key by ID.", group+" delete --help")
	return steps
}
