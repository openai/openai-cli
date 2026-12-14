package admin

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/openai/openai-cli/internal/commands/inventory"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/openai/openai-go/v4/packages/param"
)

type auditHealthOptions struct {
	enabled       bool
	inherited     bool
	storage       func(context.Context, string) []inventory.StorageCheck
	permissions   map[string]bool
	cutoff        *time.Time
	allowedOwners map[string]bool
}

type projectOwnerFinding struct {
	ProjectID string `json:"project_id"`
	UserID    string `json:"user_id"`
}

type projectHealthCheck struct {
	ProjectID string `json:"project_id"`
	Check     string `json:"check"`
	Status    string `json:"status"`
}

func auditProjectHealth(ctx context.Context, report *organizationAudit, projects openai.AdminOrganizationProjectService, id string, opts []option.RequestOption, health auditHealthOptions, validID func(string) bool) string {
	access := auditProjectAccess(ctx, report, projects, id, opts, health, validID)
	*report.Health = append(*report.Health, projectHealthCheck{id, "project_access_assignments", access})
	if ctx.Err() != nil {
		return access
	}
	page, err := projects.SpendAlerts.List(ctx, id, openai.AdminOrganizationProjectSpendAlertListParams{Limit: openai.Int(1)}, opts...)
	present, gap := cursorPresence(id, page, err, func(a openai.ProjectSpendAlert) bool {
		return auditProjectMatches(id, a.JSON.ExtraFields) && auditString(a.JSON.ID) && validID(a.ID) && a.JSON.Object.Valid() && a.Object == "project.spend_alert"
	})
	status := "missing"
	if gap != nil {
		gap.Stage, gap.ProjectID = "project_spend_alerts", id
		report.Unknown = append(report.Unknown, *gap)
		status = "unknown"
	} else if present {
		status = "present"
	}
	*report.Health = append(*report.Health, projectHealthCheck{id, "project_spend_alerts", status})
	return access
}

// One assignment establishes presence. Owner and permission comparisons
// share complete principal lists, even after confirming an assignment.
func auditProjectAccess(ctx context.Context, report *organizationAudit, projects openai.AdminOrganizationProjectService, id string, opts []option.RequestOption, health auditHealthOptions, validID func(string) bool) string {
	var users bool
	var userGap, groupGap *organizationAuditGap
	allUsers := len(health.allowedOwners) > 0 || len(health.permissions) > 0
	allGroups := health.inherited || len(health.permissions) > 0
	if allUsers {
		users, userGap = auditProjectUsers(ctx, report, projects, id, health, validID, opts)
		stage := "project_users"
		if len(health.allowedOwners) > 0 {
			stage = "project_user_roles"
		}
		report.addAccessGap(userGap, stage, id, "")
	} else {
		page, err := projects.Users.List(ctx, id, openai.AdminOrganizationProjectUserListParams{Limit: openai.Int(1)}, opts...)
		users, userGap = cursorPresence(id, page, err, func(u openai.ProjectUser) bool {
			return validProjectUser(id, u, validID)
		})
	}

	validGroup := func(g openai.ProjectGroup) bool {
		return auditString(g.JSON.GroupID) && validID(g.GroupID) && auditString(g.JSON.ProjectID) && g.ProjectID == id && g.JSON.Object.Valid() && g.Object == "project.group"
	}
	var groups []string
	if allGroups && ctx.Err() == nil {
		groups, groupGap = collectNextAuditIDs(ctx, id, validID, func(after param.Opt[string]) (*pagination.NextCursorPage[openai.ProjectGroup], error) {
			return projects.Groups.List(ctx, id, openai.AdminOrganizationProjectGroupListParams{After: after, Limit: openai.Int(100)}, opts...)
		}, func(g openai.ProjectGroup) (string, bool) { return g.GroupID, validGroup(g) })
		report.addAccessGap(groupGap, "project_groups", id, "")
		if health.inherited {
			// The inherited-owner pass shares its role reads with permission checks.
			report.projectGroups[id] = groups
		} else {
			for _, group := range groups {
				if ctx.Err() != nil {
					break
				}
				report.checkProjectRoles(ctx, projects, id, accessSource{Type: "group", ID: group}, health, validID, opts)
			}
		}
	}
	if users || len(groups) > 0 {
		return "present"
	}
	if ctx.Err() != nil {
		return "unknown"
	}

	page, err := projects.ServiceAccounts.List(ctx, id, openai.AdminOrganizationProjectServiceAccountListParams{Limit: openai.Int(1)}, opts...)
	accounts, accountGap := cursorPresence(id, page, err, func(a openai.ProjectServiceAccount) bool {
		return auditProjectMatches(id, a.JSON.ExtraFields) && auditString(a.JSON.ID) && validID(a.ID) && a.JSON.Object.Valid() && a.Object == "organization.project.service_account"
	})
	if accounts {
		return "present"
	}
	if !allGroups && ctx.Err() == nil {
		groups, err := projects.Groups.List(ctx, id, openai.AdminOrganizationProjectGroupListParams{Limit: openai.Int(1)}, opts...)
		if err != nil {
			groupGap = auditRequestFailure(err)
		} else if !validAuditNextPage(id, groups) {
			groupGap = &organizationAuditGap{Reason: "invalid_page"}
		} else {
			var present bool
			present, groupGap = listPresence(groups.Data, groups.HasMore, validGroup)
			if present {
				return "present"
			}
		}
	}

	// Only unresolved presence probes add gaps. We recorded owner gaps above.
	if userGap == nil && accountGap == nil && groupGap == nil && ctx.Err() == nil {
		return "missing"
	}
	if !allUsers {
		report.addAccessGap(userGap, "project_users", id, "")
	}
	report.addAccessGap(accountGap, "project_service_accounts", id, "")
	if !allGroups {
		report.addAccessGap(groupGap, "project_groups", id, "")
	}
	return "unknown"
}

func cursorPresence[T any](projectID string, page *pagination.ConversationCursorPage[T], err error, valid func(T) bool) (bool, *organizationAuditGap) {
	if err != nil {
		return false, auditRequestFailure(err)
	}
	if !validAuditCursorPage(projectID, page) {
		return false, &organizationAuditGap{Reason: "invalid_page"}
	}
	return listPresence(page.Data, page.HasMore, valid)
}

func listPresence[T any](records []T, hasMore bool, valid func(T) bool) (bool, *organizationAuditGap) {
	for _, record := range records {
		if valid(record) {
			return true, nil
		}
	}
	if len(records) != 0 || hasMore {
		return false, &organizationAuditGap{Reason: "invalid_page"}
	}
	return false, nil
}

func validProjectUser(projectID string, u openai.ProjectUser, validID func(string) bool) bool {
	return auditProjectMatches(projectID, u.JSON.ExtraFields) && auditString(u.JSON.ID) && validID(u.ID) && u.JSON.Object.Valid() && u.Object == "organization.project.user"
}

func auditProjectUsers(ctx context.Context, report *organizationAudit, projects openai.AdminOrganizationProjectService, projectID string, health auditHealthOptions, validID func(string) bool, opts []option.RequestOption) (bool, *organizationAuditGap) {
	owners := make(map[string]bool)
	present := false
	unknownRole := false
	ids, gap := collectAuditIDs(ctx, projectID, validID, func(after string) (*pagination.ConversationCursorPage[openai.ProjectUser], error) {
		params := openai.AdminOrganizationProjectUserListParams{Limit: openai.Int(100)}
		if after != "" {
			params.After = openai.String(after)
		}
		return projects.Users.List(ctx, projectID, params, opts...)
	}, func(user openai.ProjectUser) (string, bool) {
		if !validProjectUser(projectID, user, validID) {
			return user.ID, false
		}
		present = true
		if len(health.allowedOwners) > 0 {
			if !user.JSON.Role.Valid() || user.Role != "member" && user.Role != "owner" {
				unknownRole = true
			}
			owners[user.ID] = user.Role == "owner"
		}
		return user.ID, true
	})
	if gap == nil && unknownRole {
		gap = &organizationAuditGap{Reason: "invalid_record"}
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if len(health.permissions) > 0 {
			report.checkProjectRoles(ctx, projects, projectID, accessSource{Type: "user", ID: id}, health, validID, opts)
		}
		if owners[id] && !health.allowedOwners[id] {
			*report.UnexpectedOwners = append(*report.UnexpectedOwners, projectOwnerFinding{projectID, id})
		}
	}
	return present, gap
}

func writeProjectHealth(out io.Writer, report organizationAudit) error {
	if _, err := fmt.Fprintln(out, "\nProject configuration"); err != nil {
		return err
	}
	for _, check := range *report.Health {
		label := "Project access assignments"
		switch check.Check {
		case "project_spend_alerts":
			label = "Project spend alerts"
		case "project_access_or_keys":
			if check.Status == "missing" {
				if _, err := fmt.Fprintf(out, "Project %s · No visible access assignments or API keys.\n", check.ProjectID); err != nil {
					return err
				}
			}

			continue
		}
		if _, err := fmt.Fprintf(out, "Project %s · %s: %s\n", check.ProjectID, label, check.Status); err != nil {
			return err
		}
	}
	if report.Resources != nil && len(*report.Resources) > 0 {
		if _, err := fmt.Fprintln(out, "\nProject resources"); err != nil {
			return err
		}
		for _, resources := range *report.Resources {
			if err := resources.write(out); err != nil {
				return err
			}
		}
	}
	if err := report.writePermissionFindings(out); err != nil {
		return err
	}
	if report.KeyUsage != nil {
		for _, plan := range *report.KeyUsage {
			// The audit reports organization selection once and lists gaps separately.
			if err := writeKeyReview(out, plan, "project "+plan.ProjectID, true); err != nil {
				return err
			}
		}
	}
	if report.UnexpectedOwners != nil {
		if _, err := fmt.Fprintf(out, "Project owners outside your list in pages read: %d\n", len(*report.UnexpectedOwners)); err != nil {
			return err
		}
		for _, owner := range *report.UnexpectedOwners {
			if _, err := fmt.Fprintf(out, "Project %s · user %s\n", owner.ProjectID, owner.UserID); err != nil {
				return err
			}
		}
	}
	return nil
}
