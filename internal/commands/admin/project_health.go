package admin

import (
	"context"
	"fmt"
	"io"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/pagination"
)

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
			return cursorPresence(page, err, func(u openai.ProjectUser) string { return u.ID })
		}},
		{"project_service_accounts", func() (bool, *organizationAuditGap) {
			page, err := projects.ServiceAccounts.List(ctx, id, openai.AdminOrganizationProjectServiceAccountListParams{Limit: openai.Int(1)}, opts...)
			return cursorPresence(page, err, func(a openai.ProjectServiceAccount) string { return a.ID })
		}},
		{"project_groups", func() (bool, *organizationAuditGap) {
			page, err := projects.Groups.List(ctx, id, openai.AdminOrganizationProjectGroupListParams{Limit: openai.Int(1)}, opts...)
			if err != nil {
				return false, auditRequestFailure(err)
			}
			if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
				return false, &organizationAuditGap{Reason: "invalid_page"}
			}
			return listPresence(page.Data, page.HasMore, func(g openai.ProjectGroup) string { return g.GroupID })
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
	present, gap := cursorPresence(page, err, func(a openai.ProjectSpendAlert) string { return a.ID })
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

func cursorPresence[T any](page *pagination.ConversationCursorPage[T], err error, id func(T) string) (bool, *organizationAuditGap) {
	if err != nil {
		return false, auditRequestFailure(err)
	}
	if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
		return false, &organizationAuditGap{Reason: "invalid_page"}
	}
	return listPresence(page.Data, page.HasMore, id)
}

func listPresence[T any](records []T, hasMore bool, id func(T) string) (bool, *organizationAuditGap) {
	for _, record := range records {
		if auditResourceID(id(record)) {
			return true, nil
		}
	}
	if len(records) != 0 || hasMore {
		return false, &organizationAuditGap{Reason: "invalid_page"}
	}
	return false, nil
}

func writeProjectHealth(out io.Writer, checks []projectHealthCheck) error {
	if _, err := fmt.Fprintln(out, "\nProject configuration"); err != nil {
		return err
	}
	for _, check := range checks {
		label := "Project access assignments"
		if check.Check == "project_spend_alerts" {
			label = "Project spend alerts"
		}
		if _, err := fmt.Fprintf(out, "Project %s · %s: %s\n", check.ProjectID, label, check.Status); err != nil {
			return err
		}
	}
	return nil
}
