package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/packages/respjson"
)

type permissionFinding struct {
	ProjectID     string `json:"project_id"`
	PrincipalType string `json:"principal_type"`
	PrincipalID   string `json:"principal_id"`
	RoleID        string `json:"role_id"`
	Permission    string `json:"permission"`
}

// Read each principal's project roles once. A permission match is evidence
// about the listed principal, even if assignment_sources is unavailable.
// Owner comparisons need a predefined role, independently of its permission list.
func (report *organizationAudit) checkProjectRoles(ctx context.Context, projects openai.AdminOrganizationProjectService, projectID string, principal accessSource, health auditHealthOptions, validID func(string) bool, opts []option.RequestOption) bool {
	matches := make(map[string][]string)
	checkOwner := health.inherited && principal.Type == "group"
	incomplete, ownerIncomplete := false, false
	check := func(id, resource string, fields map[string]respjson.Field, idField, predefined, permissions respjson.Field) (string, bool) {
		if !auditProjectMatches(projectID, fields) || !auditString(idField) || resource != "api.project" ||
			!validRoleScope(id, "project", projectID, predefined.Raw() == "true") {
			return id, false
		}
		if checkOwner && !auditBool(predefined) {
			ownerIncomplete = true
		}
		if len(health.permissions) > 0 {
			granted, ok := matchingPermissions(permissions, health.permissions)
			if !ok {
				incomplete = true
			} else if len(granted) > 0 {
				matches[id] = granted
			}
		}
		return id, true
	}
	var roles []string
	var gap *organizationAuditGap
	if principal.Type == "user" {
		roles, gap = collectNextAuditIDs(ctx, projectID, validID, func(after param.Opt[string]) (*pagination.NextCursorPage[openai.AdminOrganizationProjectUserRoleListResponse], error) {
			return listProjectUserRoles(ctx, projects, projectID, principal.ID, after, opts...)
		}, func(r openai.AdminOrganizationProjectUserRoleListResponse) (string, bool) {
			return check(r.ID, r.ResourceType, r.JSON.ExtraFields, r.JSON.ID, r.JSON.PredefinedRole, r.JSON.Permissions)
		})
	} else {
		roles, gap = collectNextAuditIDs(ctx, projectID, validID, func(after param.Opt[string]) (*pagination.NextCursorPage[openai.AdminOrganizationProjectGroupRoleListResponse], error) {
			return listProjectGroupRoles(ctx, projects, projectID, principal.ID, after, opts...)
		}, func(r openai.AdminOrganizationProjectGroupRoleListResponse) (string, bool) {
			return check(r.ID, r.ResourceType, r.JSON.ExtraFields, r.JSON.ID, r.JSON.PredefinedRole, r.JSON.Permissions)
		})
	}
	if checkOwner {
		ownerGap := gap
		if ownerGap == nil && ownerIncomplete {
			ownerGap = &organizationAuditGap{Reason: "invalid_record"}
		}
		report.addAccessGap(ownerGap, "project_group_roles", projectID, principal.ID)
	}
	if len(health.permissions) > 0 {
		if gap == nil && incomplete {
			gap = &organizationAuditGap{Reason: "invalid_record"}
		}
		if gap != nil {
			gap.Stage = "project_" + principal.Type + "_permissions"
			gap.ProjectID = projectID
			if principal.Type == "user" {
				gap.UserID = principal.ID
			} else {
				gap.GroupID = principal.ID
			}
			report.Unknown = append(report.Unknown, *gap)
		}
		// The paginator drops ambiguous IDs, including repeats on later pages.
		for _, role := range roles {
			for _, permission := range matches[role] {
				*report.PermissionFindings = append(*report.PermissionFindings, permissionFinding{
					ProjectID: projectID, PrincipalType: principal.Type, PrincipalID: principal.ID,
					RoleID: role, Permission: permission,
				})
			}
		}
	}
	const owner = "role-api-project-owner"
	return checkOwner && (slices.Contains(roles, owner) || slices.Contains(roles, owner+"__api-project__"+projectID))
}

// Avoid SDK string coercion and retain only explicitly requested permissions.
func matchingPermissions(field respjson.Field, requested map[string]bool) ([]string, bool) {
	var permissions []string
	if !field.Valid() || json.Unmarshal([]byte(field.Raw()), &permissions) != nil || permissions == nil {
		return nil, false
	}
	var matches []string
	for _, permission := range permissions {
		if permission == "" {
			return nil, false
		}
		if requested[permission] {
			matches = append(matches, permission)
		}
	}
	slices.Sort(matches)
	return slices.Compact(matches), true
}

func (report organizationAudit) writePermissionFindings(out io.Writer) error {
	if report.PermissionFindings == nil {
		return nil
	}
	if _, err := fmt.Fprintf(out, "\nProject permission matches in pages read: %d\n", len(*report.PermissionFindings)); err != nil {
		return err
	}
	for _, grant := range *report.PermissionFindings {
		if _, err := fmt.Fprintf(out, "Project %s · %s %s · role %s · %s\n", grant.ProjectID, grant.PrincipalType, grant.PrincipalID, grant.RoleID, grant.Permission); err != nil {
			return err
		}
	}
	return nil
}
