package admin

import (
	"context"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/urfave/cli/v3"
)

// RegisterOrgCommands installs task routes after the generated Admin actions and reports have been decorated.
func RegisterOrgCommands(root *cli.Command, policy Options) {
	admin := root.Command("admin")
	if admin == nil || root.Command("org") != nil || admin.Command("org") != nil {
		return
	}
	projects := admin.Command("projects")
	if projects == nil || projects.Command("list") == nil || projects.Command("create") == nil {
		return
	}
	// Each generated alias has its own command tree by this point.
	groups := []*cli.Command{admin.Command("admin-api-keys"), root.Command("admin:organization:admin-api-keys")}
	if canonical := admin.Command("organization"); canonical != nil {
		groups = append(groups, canonical.Command("admin-api-keys"))
	}
	for _, adminKeys := range groups {
		if adminKeys != nil && adminKeys.Command("cleanup") == nil {
			adminKeys.Commands = append(adminKeys.Commands, keyCleanupCommand(policy, true))
		}
	}
	projectCommands := orgActions(projects, "list", "create")
	orgProjectCreate(projectCommands.Command("create"))
	admin.Commands = append(admin.Commands, orgGroup("org", "Manage organization projects.", projectCommands))
	org := orgGroup("org", "Manage project access, inspect keys, and report organization usage and costs.")
	root.Commands = append(root.Commands, org)
	if setup := projects.Command("setup"); setup != nil {
		bootstrap := commands.CloneResourceCommand(setup)
		bootstrap.Name = "bootstrap"
		org.Commands = append(org.Commands, orgGroup("projects", "Set up a project and verify its settings.", bootstrap))
	}
	for _, parent := range []*cli.Command{admin, org} {
		parent.Commands = append(parent.Commands, orgGroup("access", "Explain project role assignments.", projectAccessExplain(policy)))
	}
	org.Commands = append(org.Commands,
		orgGroup("members", "Invite teammates to projects.", orgAccessCommand("invite", policy)),
		orgGroup("groups", "Grant groups project roles.", orgAccessCommand("grant", policy)))
	if keys := projects.Command("api-keys"); keys != nil && keys.Command("list") != nil {
		inventory := orgActions(keys, "list")
		inventory.Name, inventory.Usage = "keys", "Inspect project API keys and review stale keys."
		orgKeyList(inventory.Command("list"), policy)
		inventory.Commands = append(inventory.Commands, keyCleanupCommand(policy, false))
		org.Commands = append(org.Commands, inventory)
	}
	for _, report := range []struct {
		resource *cli.Command
		usage    string
	}{{admin.Command("usage"), "Report organization activity by project, user, key, or model."}, {root.Command("costs"), "Report organization costs by project or line item."}} {
		if report.resource != nil && report.resource.Command("report") != nil {
			org.Commands = append(org.Commands, orgGroup(report.resource.Name, report.usage, commands.CloneResourceCommand(report.resource.Command("report"))))
		}
	}
	if audit := admin.Command("audit"); audit != nil {
		org.Commands = append(org.Commands, commands.CloneResourceCommand(audit))
	}
}

// Keep the generated resource identity and clone only the actions this route exposes.
func orgActions(source *cli.Command, actions ...string) *cli.Command {
	group := *source
	group.Commands = make([]*cli.Command, 0, len(actions))
	for _, name := range actions {
		group.Commands = append(group.Commands, source.Command(name))
	}
	return commands.CloneResourceCommand(&group)
}

func orgGroup(name, usage string, children ...*cli.Command) *cli.Command {
	return &cli.Command{Name: name, Usage: usage, HideHelpCommand: true, Suggest: true, Commands: children}
}

func orgProjectCreate(cmd *cli.Command) {
	cmd.Metadata["org-project-create"] = true
	cmd.UsageText = "openai admin org projects create NAME [--geography eu | --residency CONFIG] [FLAGS]"
	cmd.Arguments = []cli.Argument{&cli.StringArg{Name: "project-name"}}
	for i, flag := range cmd.Flags {
		if name, ok := flag.(*requestflag.Flag[string]); ok && name.Name == "name" {
			optional := *name
			optional.Required = false
			cmd.Flags[i] = &optional
		}
		if slices.Contains(flag.Names(), "geography") {
			// This spelling selects a modern residency. Never send both API fields.
			cmd.Flags[i] = &cli.StringFlag{Name: "geography", Usage: "Use eu for EU storage and processing.", OnlyOnce: true}
		}
	}
	cmd.Metadata["help-content"] = clihelp.Content{
		Description: "Provide a project name. --geography eu requests EU storage and processing. Your organization must be eligible.",
		Examples:    []clihelp.Example{{Description: "Create a project in Europe:", Command: "admin org projects create production --geography eu"}},
	}
}

// PrepareOrgProjectCreate translates shortcut operands after flag and stdin inputs have merged.
// The literal positional name enters the body after file expansion.
func PrepareOrgProjectCreate(cmd *cli.Command, resolved any) error {
	if cmd.Metadata["org-project-create"] != true {
		return nil
	}
	body, ok := resolved.(map[string]any)
	if !ok || cmd.Args().Present() {
		return &SetupError{message: "Provide one project name and a JSON or YAML object for additional request fields.", code: 3}
	}
	if name := cmd.StringArg("project-name"); name != "" {
		if _, supplied := body["name"]; supplied {
			return &SetupError{message: "Provide the project name once.", code: 3}
		}
		body["name"] = name
	}
	name, ok := body["name"].(string)
	if !ok || !projectSetupField(name) || containsAdminCredential(cmd, name) {
		return &SetupError{message: "Provide a valid project name.", code: 3}
	}
	geography, piped := body["geography"]
	if cmd.IsSet("geography") {
		if piped {
			return &SetupError{message: "Provide geography once, through --geography or the request body.", code: 3}
		}
		geography = cmd.String("geography")
	} else if !piped {
		return nil
	}
	region, ok := geography.(string)
	if _, hasResidency := body["residency"]; hasResidency || !ok || !strings.EqualFold(region, "eu") {
		return &SetupError{message: "Use --geography eu or one explicit residency configuration.", code: 3}
	}
	delete(body, "geography")
	body["residency"] = "EU_STORAGE_PROCESSING"
	return nil
}

func orgProjectFlag() cli.Flag {
	return &cli.StringFlag{Name: "project", Usage: "Exact active project name or ID (proj_ always selects by ID).", OnlyOnce: true, Local: true}
}

func orgKeyList(cmd *cli.Command, policy Options) {
	cmd.UsageText = "openai org keys list --project NAME_OR_ID [FLAGS]"
	delete(cmd.Metadata, "help-positional-flags")
	for i, flag := range cmd.Flags {
		// Only this route resolves the required path from --project before delegation.
		if path, ok := flag.(*requestflag.Flag[string]); ok && path.Name == "project-id" {
			optional := *path
			optional.Required = false
			cmd.Flags[i] = &optional
		}
	}
	cmd.Flags = append(cmd.Flags, orgProjectFlag())
	cmd.Metadata["help-content"] = clihelp.Content{
		Description: "Select a project by exact name or ID. Visibility follows the Admin API. Use --owner-project-access any to request all enabled keys.",
		Examples:    []clihelp.Example{{Description: "Inspect a project's keys:", Command: "org keys list --project production"}},
	}
	action := cmd.Action
	cmd.Action = func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Args().Present() || (cmd.String("project") != "") == cmd.IsSet("project-id") {
			return &SetupError{message: "Select one project with --project NAME_OR_ID or --project-id ID.", code: 3}
		}
		if target := cmd.String("project"); target != "" {
			org, err := orgWorkflowClient(cmd, policy)
			if err != nil {
				return err
			}
			id, err := resolveOrgProject(ctx, cmd, org, target)
			if err != nil {
				return err
			}
			if err := cmd.Set("project-id", id); err != nil {
				return err
			}
		}
		return action(ctx, cmd)
	}
}

func orgWorkflowClient(cmd *cli.Command, policy Options, overrides ...option.RequestOption) (openai.AdminOrganizationService, error) {
	if err := CheckCredentials(cmd); err != nil {
		return openai.AdminOrganizationService{}, err
	}
	opts, _, err := adminSetupRequestOptions(cmd, policy.DefaultRequestOptions)
	if err != nil {
		return openai.AdminOrganizationService{}, err
	}
	return openai.NewClient(append(opts, overrides...)...).Admin.Organization, nil
}

func orgAccessCommand(action string, policy Options) *cli.Command {
	operand, usage, example := "email", "Invite a teammate as an organization reader with a project role.", "org members invite alice@example.com --project production"
	if action == "grant" {
		operand, usage, example = "group", "Grant a group a role in one project.", "org groups grant engineering --project production --role member"
	}
	return &cli.Command{
		Name: action, Usage: usage, ArgsUsage: strings.ToUpper(operand), HideHelpCommand: true,
		Arguments: []cli.Argument{&cli.StringArg{Name: operand, Required: true}},
		Flags:     []cli.Flag{orgProjectFlag(), &cli.StringFlag{Name: "role", Usage: "Project role. Invitations accept member or owner. Grants also accept exact role names or IDs.", Value: "member", OnlyOnce: true}},
		Metadata: map[string]any{
			CredentialsRequiredMetadata:   true,
			"completion-root-flag-values": map[string][]string{"format": projectSetupFormats},
			"help-content":                clihelp.Content{Description: usage, Examples: []clihelp.Example{{Description: "Apply and verify project access:", Command: example}}},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runOrgAccess(ctx, cmd, policy, action, cmd.StringArg(operand))
		},
	}
}

func runOrgAccess(ctx context.Context, cmd *cli.Command, policy Options, action, operand string) error {
	target, role := cmd.String("project"), cmd.String("role")
	if cmd.Args().Present() || !projectSetupField(target) || !projectSetupField(operand) || !projectSetupField(role) ||
		containsAdminCredential(cmd, target) || containsAdminCredential(cmd, operand) || containsAdminCredential(cmd, role) {
		return &SetupError{message: "Provide one recipient or group, --project NAME_OR_ID, and a valid project role.", code: 3}
	}
	root := cmd.Root()
	format := output.FormatOptions{Format: root.String("format"), Transform: root.String("transform"), RawOutput: root.Bool("raw-output"), Title: "Project access"}
	mode := output.ResolveFormat(format)
	if !slices.Contains(projectSetupFormats, mode) {
		return &SetupError{message: "Use --format text, json, jsonl, yaml, raw, or pretty for project access.", code: 3}
	}
	ctx, stop := adminSetupSignalContext(ctx)
	defer stop()
	org, err := orgWorkflowClient(cmd, policy, requestconfig.ConfirmedMutationOptions(cmd, false)...)
	if err != nil {
		return err
	}
	run := projectSetupRun{ctx: ctx, cmd: cmd, org: org}
	project, err := resolveOrgProject(ctx, cmd, org, target)
	if err != nil {
		return err
	}
	run.result.ProjectID, run.input.ProjectID = project, project
	if action == "invite" {
		run.accessRecovery = projectSetupRecovery(cmd, "admin invites list")
		run.input.Email, run.input.Role = operand, role
		run.input.Invite, run.input.SendFirstInvite = true, true
		if err := run.input.validate(cmd); err != nil {
			return err
		}
		if err := run.invite(); err != nil {
			return err
		}
	} else {
		run.accessRecovery = projectSetupRecovery(cmd, "admin projects groups list --project-id "+project)
		run.input.GroupID, err = resolveOrgGroup(ctx, cmd, org, operand)
		if err != nil {
			return err
		}
		run.input.GroupRoleID, err = resolveOrgProjectRole(ctx, cmd, org, project, role)
		if err != nil {
			return err
		}
		if err := run.group(); err != nil {
			return err
		}
	}
	if err := writeProjectSetupReceipt(cmd, policy, format, mode, run.result.summary(), run.result); err != nil {
		return &SetupError{message: "Access was verified, but the receipt could not be written. Inspect project " + project + " before retrying."}
	}
	return nil
}
