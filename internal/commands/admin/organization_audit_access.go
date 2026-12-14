package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/packages/respjson"
)

func (report *organizationAudit) checkOrganizationAlerts(ctx context.Context, org openai.AdminOrganizationService, validID func(string) bool, opts []option.RequestOption) {
	page, err := org.SpendAlerts.List(ctx, openai.AdminOrganizationSpendAlertListParams{Limit: openai.Int(1)}, opts...)
	present, gap := cursorPresence(page, err, func(a openai.OrganizationSpendAlert) bool {
		return auditString(a.JSON.ID) && validID(a.ID) && a.JSON.Object.Valid() && a.Object == "organization.spend_alert"
	})
	switch {
	case gap != nil:
		report.OrganizationAlerts = "unknown"
		gap.Stage = "organization_spend_alerts"
		report.Unknown = append(report.Unknown, *gap)
	case present:
		report.OrganizationAlerts = "present"
	default:
		report.OrganizationAlerts = "missing"
	}
}

// Keep each source separate. Organization ownership does not establish a
// particular project role, and a user can belong to more than one owner group.
type ownerAssignment struct {
	Scope     string `json:"scope"`
	ProjectID string `json:"project_id,omitempty"`
	GroupID   string `json:"group_id,omitempty"`
	UserID    string `json:"user_id"`
}

type ownerGroupMembers struct {
	ids []string
	gap *organizationAuditGap
}

func (report *organizationAudit) checkAdditionalOwners(ctx context.Context, org openai.AdminOrganizationService, organizationID string, projectIDs []string, allowed map[string]bool, validID func(string) bool, opts []option.RequestOption) {
	report.AdditionalOwners = &[]ownerAssignment{}
	limit := openai.Int(100)
	owners := map[string]bool{}
	users, gap := collectAuditIDs(ctx, validID, func(after string) (*pagination.ConversationCursorPage[openai.OrganizationUser], error) {
		params := openai.AdminOrganizationUserListParams{Limit: limit}
		if after != "" {
			params.After = openai.String(after)
		}
		return org.Users.List(ctx, params, opts...)
	}, func(u openai.OrganizationUser) (string, bool) {
		owners[u.ID] = u.Role == "owner"
		return u.ID, auditString(u.JSON.ID) && u.JSON.Object.Valid() && u.Object == "organization.user" && u.JSON.Role.Valid() && (u.Role == "owner" || u.Role == "reader")
	})
	report.addAccessGap(gap, "organization_users", "", "")
	for _, user := range users {
		if owners[user] && !allowed[user] {
			*report.AdditionalOwners = append(*report.AdditionalOwners, ownerAssignment{Scope: "organization", UserID: user})
		}
	}

	// Fetch each group's member list only if an owner assignment is confirmed.
	// Cache both complete and partial reads across projects for this invocation.
	members := map[string]ownerGroupMembers{}
	checkGroups := func(projectID string, groups []string) {
		scope := "organization"
		if projectID != "" {
			scope = "project"
		}
		for _, group := range groups {
			if ctx.Err() != nil {
				return
			}
			owner, gap := auditGroupOwner(ctx, org, organizationID, projectID, group, validID, opts)
			report.addAccessGap(gap, scope+"_group_roles", projectID, group)
			if !owner {
				continue
			}
			entry, read := members[group]
			if !read {
				entry.ids, entry.gap = collectNextAuditIDs(ctx, validID, func(after param.Opt[string]) (*pagination.NextCursorPage[openai.OrganizationGroupUser], error) {
					return org.Groups.Users.List(ctx, group, openai.AdminOrganizationGroupUserListParams{After: after, Limit: limit}, opts...)
				}, func(u openai.OrganizationGroupUser) (string, bool) {
					return u.ID, auditString(u.JSON.ID) && auditGroupObject(u.JSON.ExtraFields, "user", "organization.user")
				})
				members[group] = entry
			}
			report.addAccessGap(entry.gap, scope+"_group_members", projectID, group)
			for _, id := range entry.ids {
				if !allowed[id] {
					*report.AdditionalOwners = append(*report.AdditionalOwners, ownerAssignment{Scope: scope, ProjectID: projectID, GroupID: group, UserID: id})
				}
			}
		}
	}
	orgGroups, gap := collectNextAuditIDs(ctx, validID, func(after param.Opt[string]) (*pagination.NextCursorPage[openai.Group], error) {
		return org.Groups.List(ctx, openai.AdminOrganizationGroupListParams{After: after, Limit: limit}, opts...)
	}, func(g openai.Group) (string, bool) {
		return g.ID, auditString(g.JSON.ID) && auditGroupObject(g.JSON.ExtraFields, "group")
	})
	report.addAccessGap(gap, "organization_groups", "", "")
	checkGroups("", orgGroups)
	for _, projectID := range projectIDs {
		if ctx.Err() != nil {
			return
		}
		checkGroups(projectID, report.projectGroups[projectID])
	}
}

// Group and member lists can omit object. Reject an explicit conflicting type.
func auditGroupObject(fields map[string]respjson.Field, allowed ...string) bool {
	field, present := fields["object"]
	if !present {
		return true
	}
	var kind string
	return json.Unmarshal([]byte(field.Raw()), &kind) == nil && slices.Contains(allowed, kind)
}

func (report *organizationAudit) addAccessGap(gap *organizationAuditGap, stage, projectID, groupID string) {
	if gap != nil {
		copy := *gap
		copy.Stage, copy.ProjectID, copy.GroupID = stage, projectID, groupID
		report.Unknown = append(report.Unknown, copy)
	}
}

// A display name can also belong to a custom role. Only the predefined ID
// or its exact, scope-qualified form establishes an owner grant.
func auditGroupOwner(ctx context.Context, org openai.AdminOrganizationService, organizationID, projectID, groupID string, validID func(string) bool, opts []option.RequestOption) (bool, *organizationAuditGap) {
	scope, id := "organization", organizationID
	if projectID != "" {
		scope, id = "project", projectID
	}
	base := "role-api-" + scope + "-owner"
	prefix := base + "__api-" + scope + "__"
	needsOrg := false
	check := func(role, resource string, predefined bool) (string, bool) {
		if resource != "api."+scope {
			return role, false
		}
		if strings.HasPrefix(role, "role-api-project-") && scope != "project" ||
			strings.HasPrefix(role, "role-api-organization-") && scope != "organization" {
			return role, false
		}
		if strings.HasPrefix(role, base+"__") {
			if !strings.HasPrefix(role, prefix) {
				return role, false
			}
			if id == "" {
				needsOrg = true
			}
			return role, predefined && id != "" && role == prefix+id
		}
		return role, role != base || predefined
	}
	limit := openai.Int(100)
	var roles []string
	var gap *organizationAuditGap
	if projectID == "" {
		roles, gap = collectNextAuditIDs(ctx, validID, func(after param.Opt[string]) (*pagination.NextCursorPage[openai.AdminOrganizationGroupRoleListResponse], error) {
			return org.Groups.Roles.List(ctx, groupID, openai.AdminOrganizationGroupRoleListParams{After: after, Limit: limit}, opts...)
		}, func(r openai.AdminOrganizationGroupRoleListResponse) (string, bool) {
			if !auditString(r.JSON.ID) || !r.JSON.ResourceType.Valid() || !auditBool(r.JSON.PredefinedRole) {
				return r.ID, false
			}
			return check(r.ID, r.ResourceType, r.PredefinedRole)
		})
	} else {
		roles, gap = collectNextAuditIDs(ctx, validID, func(after param.Opt[string]) (*pagination.NextCursorPage[openai.AdminOrganizationProjectGroupRoleListResponse], error) {
			return org.Projects.Groups.Roles.List(ctx, projectID, groupID, openai.AdminOrganizationProjectGroupRoleListParams{After: after, Limit: limit}, opts...)
		}, func(r openai.AdminOrganizationProjectGroupRoleListResponse) (string, bool) {
			if !auditString(r.JSON.ID) || !r.JSON.ResourceType.Valid() || !auditBool(r.JSON.PredefinedRole) {
				return r.ID, false
			}
			return check(r.ID, r.ResourceType, r.PredefinedRole)
		})
	}
	if needsOrg && gap != nil && gap.Reason == "invalid_record" {
		gap.Reason = "organization_required"
	}
	return slices.Contains(roles, base) || slices.Contains(roles, prefix+id), gap
}

func validAuditNextPage[T any](page *pagination.NextCursorPage[T]) bool {
	if page == nil || !page.JSON.Data.Valid() || !validAuditList(page.JSON.HasMore, page.JSON.ExtraFields) {
		return false
	}
	if page.HasMore {
		return auditString(page.JSON.Next) && page.Next != ""
	}
	return page.JSON.Next.Raw() == respjson.Omitted || page.JSON.Next.Raw() == respjson.Null
}

func collectNextAuditIDs[T any](ctx context.Context, validID func(string) bool, fetch func(param.Opt[string]) (*pagination.NextCursorPage[T], error), check func(T) (string, bool)) ([]string, *organizationAuditGap) {
	return collectAuditPages(ctx, validID, func(after string) auditPage[T] {
		var cursor param.Opt[string]
		if after != "" {
			cursor = openai.String(after)
		}
		page, err := fetch(cursor)
		if err != nil {
			return auditPage[T]{gap: auditRequestFailure(err)}
		}
		next, err := orgNextPage(page)
		if err != nil || !validAuditNextPage(page) {
			return auditPage[T]{gap: &organizationAuditGap{Reason: "invalid_page"}}
		}
		return auditPage[T]{records: next.rows, more: next.next != "", next: next.next}
	}, check)
}

func (report organizationAudit) writeAdditionalChecks(out io.Writer) error {
	if report.OrganizationAlerts != "" {
		if _, err := fmt.Fprintf(out, "\nOrganization spend alerts: %s\n", report.OrganizationAlerts); err != nil {
			return err
		}
	}
	if report.AdditionalOwners == nil {
		return nil
	}
	if _, err := fmt.Fprintf(out, "\nOrganization and group owner assignments outside your list in pages read: %d\n", len(*report.AdditionalOwners)); err != nil {
		return err
	}
	for _, grant := range *report.AdditionalOwners {
		label := "Organization"
		if grant.ProjectID != "" {
			label = "Project " + grant.ProjectID
		}
		if grant.GroupID != "" {
			label += " · group " + grant.GroupID
		}
		if _, err := fmt.Fprintf(out, "%s · user %s\n", label, grant.UserID); err != nil {
			return err
		}
	}
	return nil
}
