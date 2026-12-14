package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/urfave/cli/v3"
)

func projectAccessExplain(policy Options) *cli.Command {
	return &cli.Command{
		Name: "explain", Usage: "Show organization and project roles, permissions, and assignment sources.", HideHelpCommand: true,
		Flags: []cli.Flag{orgProjectFlag(), &cli.StringFlag{Name: "user-id", Usage: "Inspect this user's roles.", OnlyOnce: true}, &cli.StringFlag{Name: "group-id", Usage: "Inspect this group's roles.", OnlyOnce: true}},
		Metadata: map[string]any{CredentialsRequiredMetadata: true, "completion-root-flag-values": map[string][]string{"format": projectSetupFormats}, "help-content": clihelp.Content{
			Description: "Read the role assignments reported for one principal at organization and project scope. Assignment sources identify direct and inherited roles when available.",
			Notes:       "Permission names come from the role definitions. A specific API request can require additional conditions. Incomplete reads return a partial report and a nonzero exit status.",
			Examples:    []clihelp.Example{{Description: "Explain a user's project access:", Command: "org access explain --project production --user-id user_123 --format json"}},
		}},
		Action: func(ctx context.Context, cmd *cli.Command) error { return runProjectAccessExplain(ctx, cmd, policy) },
	}
}

type accessSource struct {
	Type string `json:"principal_type"`
	ID   string `json:"principal_id"`
}
type accessRole struct {
	ResourceType      string         `json:"resource_type"`
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Permissions       []string       `json:"permissions"`
	AssignmentSources []accessSource `json:"assignment_sources"`
}
type accessScope struct {
	Scope  string       `json:"scope"`
	Roles  []accessRole `json:"roles"`
	Status string       `json:"status"`
	Detail string       `json:"detail,omitempty"`
}
type accessReport struct {
	ProjectID string        `json:"project_id"`
	Principal accessSource  `json:"principal"`
	Scopes    []accessScope `json:"scopes"`
}

func runProjectAccessExplain(ctx context.Context, cmd *cli.Command, policy Options) error {
	user, group, target := cmd.String("user-id"), cmd.String("group-id"), cmd.String("project")
	principal := accessSource{Type: "user", ID: user}
	if group != "" {
		principal = accessSource{Type: "group", ID: group}
	}
	if cmd.Args().Present() || cmd.IsSet("user-id") == cmd.IsSet("group-id") || !validAccessID(cmd, principal.ID) || !projectSetupField(target) || containsAdminCredential(cmd, target) {
		return &SetupError{message: "Supply --project NAME_OR_ID and exactly one --user-id or --group-id.", code: 3}
	}
	root := cmd.Root()
	format := output.FormatOptions{Format: root.String("format"), Transform: root.String("transform"), RawOutput: root.Bool("raw-output"), Title: "Project access"}
	mode := output.ResolveFormat(format)
	if !slices.Contains(projectSetupFormats, mode) {
		return &SetupError{message: "For project access use --format text, json, jsonl, yaml, raw, or pretty.", code: 3}
	}
	org, err := orgWorkflowClient(cmd, policy)
	if err != nil {
		return err
	}
	projectID, err := resolveOrgProject(ctx, cmd, org, target)
	if err != nil {
		return err
	}
	report := accessReport{ProjectID: projectID, Principal: principal}
	limit := openai.Int(100)
	if group != "" {
		report.Scopes = append(report.Scopes, readAccessScope(ctx, cmd, "organization", func(after param.Opt[string], capture option.RequestOption) (*pagination.NextCursorPage[openai.AdminOrganizationGroupRoleListResponse], error) {
			return org.Groups.Roles.List(ctx, group, openai.AdminOrganizationGroupRoleListParams{After: after, Limit: limit}, capture)
		}), readAccessScope(ctx, cmd, "project", func(after param.Opt[string], capture option.RequestOption) (*pagination.NextCursorPage[openai.AdminOrganizationProjectGroupRoleListResponse], error) {
			return listProjectGroupRoles(ctx, org.Projects, projectID, group, after, capture)
		}))
	} else {
		report.Scopes = append(report.Scopes, readAccessScope(ctx, cmd, "organization", func(after param.Opt[string], capture option.RequestOption) (*pagination.NextCursorPage[openai.AdminOrganizationUserRoleListResponse], error) {
			return org.Users.Roles.List(ctx, user, openai.AdminOrganizationUserRoleListParams{After: after, Limit: limit}, capture)
		}), readAccessScope(ctx, cmd, "project", func(after param.Opt[string], capture option.RequestOption) (*pagination.NextCursorPage[openai.AdminOrganizationProjectUserRoleListResponse], error) {
			return listProjectUserRoles(ctx, org.Projects, projectID, user, after, capture)
		}))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	err = writeProjectSetupReceipt(cmd, policy, format, mode, report.text(), report)
	if err != nil {
		return err
	}
	for _, scope := range report.Scopes {
		if scope.Status != "complete" {
			return &SetupError{message: "Project access report is partial. Check the scope details."}
		}
	}
	return nil
}

// Each endpoint returns the same public role shape with a distinct SDK type.
func readAccessScope[T interface{ RawJSON() string }](ctx context.Context, cmd *cli.Command, scope string, list func(param.Opt[string], option.RequestOption) (*pagination.NextCursorPage[T], error)) accessScope {
	result := accessScope{Scope: scope, Roles: []accessRole{}, Status: "complete"}
	var after param.Opt[string]
	seenCursors := map[string]bool{}
	seenRoles := map[string]bool{}
	ambiguous := map[string]bool{}
	for ctx.Err() == nil {
		var response *http.Response
		raw, err := list(after, option.WithResponseInto(&response))
		if err != nil || !projectSetupHTTPSuccess(response) {
			result.Status, result.Detail = "partial", "The API could not list all roles."
			if response != nil {
				result.Detail = fmt.Sprintf("The role list returned HTTP %d.", response.StatusCode)
			}
			break
		}
		page, err := orgNextPage(raw)
		if err != nil {
			result.Status, result.Detail = "partial", "The API returned an incomplete role list."
			break
		}
		for _, row := range page.rows {
			var role accessRole
			decodeErr := json.Unmarshal([]byte(row.RawJSON()), &role)
			if seenRoles[role.ID] {
				ambiguous[role.ID] = true
			}
			seenRoles[role.ID] = true
			if decodeErr != nil || !validAccessID(cmd, role.ID) || role.ResourceType != "api."+scope || !projectSetupField(role.Name) || containsAdminCredential(cmd, role.Name) || ambiguous[role.ID] {
				result.Status, result.Detail = "partial", "The API returned an incomplete or inconsistent role list."
				continue
			}
			if !validAccessRoleFields(cmd, &role) {
				result.Status, result.Detail = "partial", "Some roles have unknown permissions or assignment sources."
			}
			result.Roles = append(result.Roles, role)
		}
		if page.next == "" {
			break
		}
		if seenCursors[page.next] {
			result.Status, result.Detail = "partial", "The API repeated a role list cursor."
			break
		}
		seenCursors[page.next] = true
		after = openai.String(page.next)
	}
	result.Roles = slices.DeleteFunc(result.Roles, func(role accessRole) bool { return ambiguous[role.ID] })
	slices.SortFunc(result.Roles, func(a, b accessRole) int { return cmp.Compare(a.ID, b.ID) })
	return result
}

func validAccessID(cmd *cli.Command, id string) bool {
	return auditResourceID(id) && !containsAdminCredential(cmd, id)
}

func validAccessRoleFields(cmd *cli.Command, role *accessRole) bool {
	for _, p := range role.Permissions {
		if !projectSetupField(p) || containsAdminCredential(cmd, p) {
			role.Permissions = nil
			break
		}
	}
	for _, source := range role.AssignmentSources {
		if !validAccessID(cmd, source.ID) || !projectSetupID(cmd, source.Type) {
			role.AssignmentSources = nil
			break
		}
	}
	slices.Sort(role.Permissions)
	slices.SortFunc(role.AssignmentSources, func(a, b accessSource) int {
		if d := cmp.Compare(a.Type, b.Type); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return role.Permissions != nil && len(role.AssignmentSources) > 0
}

func (report accessReport) text() string {
	lines := []string{fmt.Sprintf("Project %s · %s %s", report.ProjectID, report.Principal.Type, report.Principal.ID)}
	for _, scope := range report.Scopes {
		lines = append(lines, fmt.Sprintf("%s roles (%s)", scope.Scope, scope.Status))
		if len(scope.Roles) == 0 && scope.Status == "complete" {
			lines = append(lines, "  No roles reported.")
		}
		for _, role := range scope.Roles {
			lines = append(lines, fmt.Sprintf("  %s (%s)", role.Name, role.ID))
			var sources []string
			for _, s := range role.AssignmentSources {
				sources = append(sources, s.Type+" "+s.ID)
			}
			sourceLabel := "unknown"
			if len(sources) > 0 {
				sourceLabel = strings.Join(sources, ", ")
			}
			perms := "unknown"
			if role.Permissions != nil {
				perms = strings.Join(role.Permissions, ", ")
				if perms == "" {
					perms = "none"
				}
			}
			lines = append(lines, "    Assigned through: "+sourceLabel, "    Permissions: "+perms)
		}
		if scope.Detail != "" {
			lines = append(lines, "  "+scope.Detail)
		}
	}
	return strings.Join(lines, "\n")
}

func listProjectUserRoles(ctx context.Context, projects openai.AdminOrganizationProjectService, projectID, userID string, after param.Opt[string], opts ...option.RequestOption) (*pagination.NextCursorPage[openai.AdminOrganizationProjectUserRoleListResponse], error) {
	return projects.Users.Roles.List(ctx, projectID, userID, openai.AdminOrganizationProjectUserRoleListParams{After: after, Limit: openai.Int(100)}, opts...)
}

func listProjectGroupRoles(ctx context.Context, projects openai.AdminOrganizationProjectService, projectID, groupID string, after param.Opt[string], opts ...option.RequestOption) (*pagination.NextCursorPage[openai.AdminOrganizationProjectGroupRoleListResponse], error) {
	return projects.Groups.Roles.List(ctx, projectID, groupID, openai.AdminOrganizationProjectGroupRoleListParams{After: after, Limit: openai.Int(100)}, opts...)
}
