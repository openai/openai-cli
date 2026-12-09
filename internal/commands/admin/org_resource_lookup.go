package admin

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/urfave/cli/v3"
)

// Discover names from the selected organization. A later page can contain a
// second name match, so never dispatch a write after checking just one page.
type orgLookupPage[T any] struct {
	rows []T
	next string
}

// Ineligible rows still identify the resource. An archived project can reappear
// later in a list that also contained its active record.
type orgLookupIdentity struct {
	id, name string
	eligible bool
}

var errIncompleteOrgLookup = &SetupError{message: "The API returned an incomplete resource list. Check the list before retrying."}

func orgPage[T any](rows []T, more bool, next string) (orgLookupPage[T], error) {
	if more && next == "" {
		return orgLookupPage[T]{}, errIncompleteOrgLookup
	}
	if !more {
		next = ""
	}
	return orgLookupPage[T]{rows: rows, next: next}, nil
}

func orgNextPage[T any](page *pagination.NextCursorPage[T]) (orgLookupPage[T], error) {
	if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() || (page.HasMore && !page.JSON.Next.Valid()) {
		return orgLookupPage[T]{}, errIncompleteOrgLookup
	}
	return orgPage(page.Data, page.HasMore, page.Next)
}

func resolveOrgResource[T any](ctx context.Context, cmd *cli.Command, resource, target string, idOnly bool, validID func(*cli.Command, string) bool,
	list func(string) (orgLookupPage[T], error), identity func(T) (orgLookupIdentity, error),
) (string, error) {
	if !projectSetupField(target) || containsAdminCredential(cmd, target) {
		return "", &SetupError{message: fmt.Sprintf("Supply a %s name or ID.", resource), code: 3}
	}
	var after, match, exactID string
	var ambiguous bool
	seenCursors := make(map[string]bool)
	seenRows := make(map[string]orgLookupIdentity)
	for {
		if ctx.Err() != nil {
			return "", projectSetupFailure(ctx, nil, "Resource lookup stopped.")
		}
		page, err := list(after)
		if err != nil {
			return "", err
		}
		for _, row := range page.rows {
			entry, err := identity(row)
			if err != nil {
				return "", err
			}
			if previous, ok := seenRows[entry.id]; ok && previous != entry {
				return "", &SetupError{message: "The resource list changed during lookup. Review the current list and try again."}
			}
			seenRows[entry.id] = entry
			id := entry.id
			if !entry.eligible || (id != target && (idOnly || entry.name != target)) {
				continue
			}
			if !validID(cmd, id) || !auditResourceID(id) {
				return "", errIncompleteOrgLookup
			}
			switch {
			case id == target:
				exactID = id
			case match != "" && match != id:
				ambiguous = true
			default:
				match = id
			}
		}
		if page.next == "" {
			break
		}
		if seenCursors[page.next] {
			return "", errIncompleteOrgLookup
		}
		seenCursors[page.next] = true
		after = page.next
	}
	if exactID != "" {
		return exactID, nil
	}
	if _, seen := seenRows[target]; idOnly || seen {
		return "", &SetupError{message: fmt.Sprintf("No visible %s matches that ID. Check the selected organization and %s ID.", resource, resource)}
	}
	if ambiguous {
		return "", &SetupError{message: fmt.Sprintf("Multiple %ss match that name. Use the %s ID.", resource, resource)}
	}
	if match == "" {
		return "", &SetupError{message: fmt.Sprintf("No visible %s matches that name or ID. Check the selected organization and target.", resource)}
	}
	return match, nil
}

func resolveOrgProject(ctx context.Context, cmd *cli.Command, org openai.AdminOrganizationService, target string) (string, error) {
	idOnly := strings.HasPrefix(target, "proj_")
	return resolveOrgResource(ctx, cmd, "project", target, idOnly, projectSetupID, func(after string) (orgLookupPage[openai.Project], error) {
		query := openai.AdminOrganizationProjectListParams{IncludeArchived: openai.Bool(false), Limit: openai.Int(100)}
		if after != "" {
			query.After = openai.String(after)
		}
		var resp *http.Response
		page, err := org.Projects.List(ctx, query, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return orgLookupPage[openai.Project]{}, projectSetupFailure(ctx, resp, "Could not list projects. Check project read access.")
		}
		if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() || (page.HasMore && !page.JSON.LastID.Valid()) {
			return orgLookupPage[openai.Project]{}, errIncompleteOrgLookup
		}
		return orgPage(page.Data, page.HasMore, page.LastID)
	}, func(p openai.Project) (orgLookupIdentity, error) {
		if p.Status == "archived" || p.JSON.ArchivedAt.Valid() {
			return orgLookupIdentity{id: p.ID}, nil
		}
		if _, valid := auditProjectRecord(p); !valid || p.ID == "" || !p.JSON.Name.Valid() {
			return orgLookupIdentity{}, errIncompleteOrgLookup
		}
		return orgLookupIdentity{id: p.ID, name: p.Name, eligible: true}, nil
	})
}

// Ordinary groups can have an unprefixed hexadecimal ID. The API also
// exposes group_ examples and tenant groups with several historical prefixes.
// Never reinterpret a missing ID as another group's display name.
func groupIDSelector(target string) bool {
	return hexResourceID.MatchString(target) || strings.HasPrefix(target, "group_") || strings.HasPrefix(target, "TenantGroup_") ||
		strings.HasPrefix(target, "ttngrp_") || strings.HasPrefix(target, "tenantgrp_")
}

func resolveOrgGroup(ctx context.Context, cmd *cli.Command, org openai.AdminOrganizationService, target string) (string, error) {
	return resolveOrgResource(ctx, cmd, "group", target, groupIDSelector(target), projectSetupID, func(after string) (orgLookupPage[openai.Group], error) {
		query := openai.AdminOrganizationGroupListParams{Limit: openai.Int(100)}
		if after != "" {
			query.After = openai.String(after)
		}
		var resp *http.Response
		page, err := org.Groups.List(ctx, query, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return orgLookupPage[openai.Group]{}, projectSetupFailure(ctx, resp, "Could not list groups. Check group read access.")
		}
		return orgNextPage(page)
	}, func(g openai.Group) (orgLookupIdentity, error) {
		if !g.JSON.ID.Valid() || g.ID == "" || !g.JSON.Name.Valid() {
			return orgLookupIdentity{}, errIncompleteOrgLookup
		}
		return orgLookupIdentity{id: g.ID, name: g.Name, eligible: true}, nil
	})
}

func resolveOrgProjectRole(ctx context.Context, cmd *cli.Command, org openai.AdminOrganizationService, projectID, target string) (string, error) {
	if !projectSetupID(cmd, projectID) || !auditResourceID(projectID) {
		return "", &SetupError{message: "Supply a valid project ID.", code: 3}
	}
	idOnly := strings.HasPrefix(target, "role_") || strings.HasPrefix(target, "role-api-project-")
	return resolveOrgResource(ctx, cmd, "project role", target, idOnly, validAccessID, func(after string) (orgLookupPage[openai.Role], error) {
		query := openai.AdminOrganizationProjectRoleListParams{Limit: openai.Int(100)}
		if after != "" {
			query.After = openai.String(after)
		}
		var resp *http.Response
		page, err := org.Projects.Roles.List(ctx, projectID, query, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return orgLookupPage[openai.Role]{}, projectSetupFailure(ctx, resp, "Could not list project roles. Check project role read access.")
		}
		return orgNextPage(page)
	}, func(role openai.Role) (orgLookupIdentity, error) {
		if !role.JSON.ID.Valid() || role.ID == "" || !role.JSON.Name.Valid() || !role.JSON.ResourceType.Valid() {
			return orgLookupIdentity{}, errIncompleteOrgLookup
		}
		if role.ResourceType != "api.project" {
			return orgLookupIdentity{id: role.ID}, nil
		}
		if !projectSetupRoleID(cmd, projectID, role.ID) {
			return orgLookupIdentity{id: role.ID}, nil
		}
		if target == "member" || target == "owner" {
			base := "role-api-project-" + target
			if !role.PredefinedRole || (role.ID != base && role.ID != base+"__api-project__"+projectID) {
				return orgLookupIdentity{id: role.ID}, nil
			}
			return orgLookupIdentity{id: role.ID, name: target, eligible: true}, nil
		}
		return orgLookupIdentity{id: role.ID, name: role.Name, eligible: true}, nil
	})
}
