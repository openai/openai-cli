package admin

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

// Show one concrete example per read, even for an organization with many
// projects. Only validated resource IDs can enter a command.
func (report organizationAudit) writeNextCommands(ctx context.Context, root *cli.Command, out io.Writer) error {
	var commands []string
	seen := make(map[string]bool)
	add := func(route, project, group string) {
		if seen[route] {
			return
		}
		seen[route] = true
		if project != "" {
			route += " --project-id=" + project
		}
		if group != "" {
			route += " --group-id=" + group
		}
		commands = append(commands, route)
	}
	explain := func(project, kind, principal string) {
		key := "org access explain " + kind
		if !seen[key] {
			seen[key] = true
			commands = append(commands, "org access explain --project="+project+" --"+kind+"-id="+principal)
		}
	}
	selection, _ := request.ConfiguredProjectContext(root)
	storage := func(project string) {
		matches := selection.Project.Value == "" || selection.Project.Value == project
		if matches && !report.authorizationOverride && strings.HasPrefix(project, "proj_") && !strings.Contains(project, "~") {
			add("inventory --only files,vector-stores", project, "")
		} else {
			add("admin projects retrieve", project, "")
		}
	}
	const keys = "admin projects api-keys list --owner-project-access=any"
	const users = "admin projects users list"
	const alerts = "admin projects spend-alerts list"
	const orgAlerts = "admin spend-alerts list"
	if report.OrganizationContext != "explicit" || len(report.Unknown) > 0 {
		add("auth status", "", "")
	}
	for _, gap := range report.Unknown {
		switch gap.Stage {
		case "projects":
			add("admin projects list", "", "")
		case "project_api_keys", "project_key_inventory":
			add(keys, gap.ProjectID, "")
		case "project_user_permissions":
			explain(gap.ProjectID, "user", gap.UserID)
		case "project_group_permissions":
			explain(gap.ProjectID, "group", gap.GroupID)
		case "project_files", "project_vector_stores":
			if gap.Reason == "unsupported_context" || gap.Reason == "project_context_conflict" {
				add("admin projects retrieve", gap.ProjectID, "")
			} else {
				storage(gap.ProjectID)
			}
		case "project_users", "project_user_roles":
			add(users, gap.ProjectID, "")
		case "project_groups":
			add("admin projects groups list", gap.ProjectID, "")
		case "project_service_accounts":
			add("admin projects service-accounts list", gap.ProjectID, "")
		case "project_spend_alerts":
			add(alerts, gap.ProjectID, "")
		case "organization_spend_alerts":
			add(orgAlerts, "", "")
		case "organization_users":
			add("admin users list", "", "")
		case "organization_groups":
			add("admin groups list", "", "")
		case "organization_group_roles":
			add("admin groups roles list", "", gap.GroupID)
		case "project_group_roles":
			add("admin projects groups roles list", gap.ProjectID, gap.GroupID)
		case "project_group_members", "organization_group_members":
			add("admin groups users list", "", gap.GroupID)
		}
	}
	if len(report.Findings) > 0 {
		add(keys, report.Findings[0].ProjectID, "")
	}
	if report.KeyUsage != nil {
		for _, plan := range *report.KeyUsage {
			if len(plan.Reviewed) > 0 {
				add(keys, plan.ProjectID, "")
				break
			}
		}
	}
	if report.UnexpectedOwners != nil && len(*report.UnexpectedOwners) > 0 {
		add(users, (*report.UnexpectedOwners)[0].ProjectID, "")
	}
	if report.AdditionalOwners != nil {
		for _, grant := range *report.AdditionalOwners {
			if grant.GroupID != "" {
				add("admin groups users list", "", grant.GroupID)
			} else {
				add("admin users list", "", "")
			}
		}
	}
	if report.PermissionFindings != nil {
		for _, grant := range *report.PermissionFindings {
			explain(grant.ProjectID, grant.PrincipalType, grant.PrincipalID)
		}
	}
	if report.Resources != nil {
		for _, resource := range *report.Resources {
			if resource.Status == "missing" || resource.Files == "present" || resource.VectorStores == "present" {
				storage(resource.ProjectID)
			}
		}
	}
	if report.Health != nil {
		for _, check := range *report.Health {
			if check.Status != "missing" {
				continue
			}
			switch check.Check {
			case "project_access_assignments":
				add(users, check.ProjectID, "")
			case "project_spend_alerts":
				add(alerts, check.ProjectID, "")
			}
		}
	}
	if report.OrganizationAlerts == "missing" {
		add(orgAlerts, "", "")
	}
	if len(commands) == 0 {
		return nil
	}

	// Preserve the audit's privacy contract. Never reproduce an organization
	// ID, header, credential or custom endpoint in a suggestion.
	heading := "Next commands"
	invocation := clihelp.RecoveryInvocation(root, terminal.ParentShell(ctx))
	if options, omit := request.NextCommandOptions(root); omit || len(options) > 0 || invocation == "" {
		heading = "Next subcommands · use the same CLI, credentials and connection options"
		invocation = ""
	} else {
		invocation += " "
	}
	if _, err := fmt.Fprintln(out, "\n"+heading); err != nil {
		return err
	}
	for _, command := range commands {
		if _, err := fmt.Fprintln(out, "  "+invocation+command); err != nil {
			return err
		}
	}
	return nil
}
