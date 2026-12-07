package admin

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/pagination"
)

type auditHealthOptions struct {
	enabled       bool
	cutoff        time.Time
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

func auditProjectHealth(ctx context.Context, report *organizationAudit, projects openai.AdminOrganizationProjectService, id string, opts []option.RequestOption) {
	// One visible user, group, or service account establishes a project assignment.
	// Absence requires a complete, empty result from all three endpoints.
	probes := []struct {
		stage string
		read  func() (bool, *organizationAuditGap)
	}{
		{"project_users", func() (bool, *organizationAuditGap) {
			page, err := projects.Users.List(ctx, id, openai.AdminOrganizationProjectUserListParams{Limit: openai.Int(1)}, opts...)
			return cursorPresence(page, err, func(u openai.ProjectUser) bool {
				return u.JSON.ID.Valid() && auditResourceID(u.ID) && u.JSON.Object.Valid() && u.Object == "organization.project.user"
			})
		}},
		{"project_service_accounts", func() (bool, *organizationAuditGap) {
			page, err := projects.ServiceAccounts.List(ctx, id, openai.AdminOrganizationProjectServiceAccountListParams{Limit: openai.Int(1)}, opts...)
			return cursorPresence(page, err, func(a openai.ProjectServiceAccount) bool {
				return a.JSON.ID.Valid() && auditResourceID(a.ID) && a.JSON.Object.Valid() && a.Object == "organization.project.service_account"
			})
		}},
		{"project_groups", func() (bool, *organizationAuditGap) {
			page, err := projects.Groups.List(ctx, id, openai.AdminOrganizationProjectGroupListParams{Limit: openai.Int(1)}, opts...)
			if err != nil {
				return false, auditRequestFailure(err)
			}
			if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
				return false, &organizationAuditGap{Reason: "invalid_page"}
			}
			return listPresence(page.Data, page.HasMore, func(g openai.ProjectGroup) bool {
				return g.JSON.GroupID.Valid() && auditResourceID(g.GroupID) && g.JSON.ProjectID.Valid() && g.ProjectID == id && g.JSON.Object.Valid() && g.Object == "project.group"
			})
		}},
	}
	status := "missing"
	var gaps []organizationAuditGap
	for _, probe := range probes {
		if ctx.Err() != nil {
			return
		}
		present, gap := probe.read()
		if present {
			status, gaps = "present", nil
			break
		}
		if gap != nil {
			status = "unknown"
			gap.Stage, gap.ProjectID = probe.stage, id
			gaps = append(gaps, *gap)
		}
	}
	report.Unknown = append(report.Unknown, gaps...)
	*report.Health = append(*report.Health, projectHealthCheck{id, "project_access_assignments", status})
	if ctx.Err() != nil {
		return
	}
	page, err := projects.SpendAlerts.List(ctx, id, openai.AdminOrganizationProjectSpendAlertListParams{Limit: openai.Int(1)}, opts...)
	present, gap := cursorPresence(page, err, func(a openai.ProjectSpendAlert) bool {
		return a.JSON.ID.Valid() && auditResourceID(a.ID) && a.JSON.Object.Valid() && a.Object == "project.spend_alert"
	})
	status = "missing"
	if gap != nil {
		gap.Stage, gap.ProjectID = "project_spend_alerts", id
		report.Unknown = append(report.Unknown, *gap)
		status = "unknown"
	} else if present {
		status = "present"
	}
	*report.Health = append(*report.Health, projectHealthCheck{id, "project_spend_alerts", status})
}

func cursorPresence[T any](page *pagination.ConversationCursorPage[T], err error, valid func(T) bool) (bool, *organizationAuditGap) {
	if err != nil {
		return false, auditRequestFailure(err)
	}
	if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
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

func auditProjectOwners(ctx context.Context, report *organizationAudit, projects openai.AdminOrganizationProjectService, projectID string, allowed map[string]bool, validID func(string) bool, opts []option.RequestOption) {
	owners := make(map[string]bool)
	ids, gap := collectAuditIDs(ctx, validID, func(after string) (*pagination.ConversationCursorPage[openai.ProjectUser], error) {
		params := openai.AdminOrganizationProjectUserListParams{Limit: openai.Int(100)}
		if after != "" {
			params.After = openai.String(after)
		}
		return projects.Users.List(ctx, projectID, params, opts...)
	}, func(user openai.ProjectUser) (string, bool) {
		owners[user.ID] = user.Role == "owner"
		return user.ID, user.JSON.ID.Valid() && user.JSON.Object.Valid() && user.Object == "organization.project.user" && user.JSON.Role.Valid() && (user.Role == "member" || user.Role == "owner")
	})
	for _, id := range ids {
		if owners[id] && !allowed[id] {
			*report.UnexpectedOwners = append(*report.UnexpectedOwners, projectOwnerFinding{projectID, id})
		}
	}
	if gap != nil {
		gap.Stage, gap.ProjectID = "project_user_roles", projectID
		report.Unknown = append(report.Unknown, *gap)
	}
}

func writeProjectHealth(out io.Writer, report organizationAudit) error {
	if _, err := fmt.Fprintln(out, "\nProject configuration"); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "Organization selection: %s\n", report.OrganizationContext); err != nil {
		return err
	}
	for _, check := range *report.Health {
		label := "Project access assignments"
		if check.Check == "project_spend_alerts" {
			label = "Project spend alerts"
		}
		if _, err := fmt.Fprintf(out, "Project %s · %s: %s\n", check.ProjectID, label, check.Status); err != nil {
			return err
		}
	}
	if report.KeyUsage != nil {
		for _, plan := range *report.KeyUsage {
			if err := writeProjectKeyPlan(out, "text", plan); err != nil {
				return err
			}
		}
	}
	if report.UnexpectedOwners != nil {
		if _, err := fmt.Fprintf(out, "Project owners outside your list: %d\n", len(*report.UnexpectedOwners)); err != nil {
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
