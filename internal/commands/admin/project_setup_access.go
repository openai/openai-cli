package admin

import (
	"net/http"
	"slices"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

// An organization invitation can cover several projects. Reuse only an
// invitation for this exact project and role. Never replace another invitation.
func (r *projectSetupRun) invite() error {
	in := r.input
	svc := r.org.Invites
	project := openai.AdminOrganizationInviteNewParamsProject{ID: r.result.ProjectID, Role: in.Role}
	query := openai.AdminOrganizationInviteListParams{Limit: openai.Int(100)}
	cursors := map[string]bool{}
	var inviteID, acceptedID string
	var previouslyInvited bool
	for {
		var resp *http.Response
		list, err := svc.List(r.ctx, query, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return r.failure(resp, "Could not inspect existing invitations.")
		}
		if list == nil || !list.JSON.Data.Valid() || !list.JSON.HasMore.Valid() {
			return r.failure(nil, "The invitation list was incomplete.")
		}
		for _, invite := range list.Data {
			if in.SendFirstInvite && strings.EqualFold(invite.Email, in.Email) && slices.ContainsFunc(invite.Projects, func(p openai.InviteProject) bool {
				return p.ID == project.ID
			}) {
				previouslyInvited = true
			}
			if invite.Status == openai.InviteStatusExpired {
				continue
			}
			if invite.Email == "" || (invite.Status != openai.InviteStatusPending && invite.Status != openai.InviteStatusAccepted) {
				return r.failure(nil, "Could not identify the state or recipient of an existing invitation.")
			}
			if !strings.EqualFold(invite.Email, in.Email) {
				continue
			}
			matches, err := r.matchesInvite(&invite)
			if err != nil {
				return err
			}
			if invite.Status == openai.InviteStatusAccepted {
				if in.ProjectID != "" && matches && projectSetupID(r.cmd, invite.ID) {
					acceptedID = invite.ID
				}

				continue
			}
			if !matches || !projectSetupID(r.cmd, invite.ID) || inviteID != "" && inviteID != invite.ID {
				return r.failure(nil, "An existing invitation conflicts with the requested project access. Inspect organization invitations.")
			}
			inviteID = invite.ID
		}
		if !list.HasMore {
			break
		}
		if len(list.Data) == 0 || !projectSetupID(r.cmd, list.LastID) || cursors[list.LastID] {
			return r.failure(nil, "Could not verify the complete invitation list.")
		}
		cursors[list.LastID] = true
		query.After = openai.String(list.LastID)
	}
	if inviteID == "" {
		inviteID = acceptedID
	}
	if inviteID == "" {
		if in.ProjectID != "" {
			found, err := r.currentMember()
			if err != nil || found {
				return err
			}
			// Missing readbacks alone do not prove an earlier send failed.
			if !in.SendFirstInvite {
				return r.failure(nil, "No matching pending invitation is visible. Use --send-first-invite only if setup stopped before sending it.")
			}
			if previouslyInvited {
				return r.failure(nil, "This recipient already had an invitation for this project. Inspect the invitation history.")
			}
		}
		var resp *http.Response
		r.inviteAttempted = true
		invite, err := svc.New(r.ctx, openai.AdminOrganizationInviteNewParams{Email: in.Email, Role: openai.AdminOrganizationInviteNewParamsRoleReader, Projects: []openai.AdminOrganizationInviteNewParamsProject{project}}, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return r.failure(resp, "The invitation may have been sent. Inspect organization invitations.")
		}
		matches, err := r.matchesInvite(invite)
		if err != nil {
			return err
		}
		if !matches || !projectSetupID(r.cmd, invite.ID) {
			return r.failure(nil, "The invitation response did not confirm the requested access.")
		}
		inviteID = invite.ID
	}
	var resp *http.Response
	checked, err := svc.Get(r.ctx, inviteID, option.WithResponseInto(&resp))
	if err != nil || !projectSetupHTTPSuccess(resp) {
		return r.failure(resp, "Could not verify the invitation.")
	}
	matches, err := r.matchesInvite(checked)
	if err != nil {
		return err
	}
	if !matches || checked.ID != inviteID || (checked.Status != openai.InviteStatusPending && checked.Status != openai.InviteStatusAccepted) {
		return r.failure(nil, "The retrieved invitation did not confirm the requested access.")
	}
	if checked.Status == openai.InviteStatusAccepted {
		found, err := r.currentMember()
		if err != nil {
			return err
		}
		if !found {
			return r.failure(nil, "The invitation was accepted, but the requested project membership could not be verified.")
		}
	}
	r.result.Email, r.result.Role, r.result.InviteID, r.result.InviteStatus = in.Email, in.Role, inviteID, string(checked.Status)
	return nil
}

func (r *projectSetupRun) matchesInvite(invite *openai.Invite) (bool, error) {
	if invite == nil || !strings.EqualFold(invite.Email, r.input.Email) {
		return false, nil
	}
	// A fresh request can grant access to exactly one project. Previously
	// issued invitations can legitimately include other projects.
	if r.inviteAttempted && len(invite.Projects) != 1 {
		return false, r.failure(nil, "The new invitation did not confirm access to exactly one project. Inspect the invitation before retrying.")
	}
	var role string
	var found bool
	for _, p := range invite.Projects {
		if p.ID != r.result.ProjectID {
			continue
		}
		if found && role != p.Role {
			return false, r.failure(nil, "The invitation reports conflicting roles for this project. Inspect the invitation before continuing.")
		}
		role, found = p.Role, true
	}
	return found && role == r.input.Role && invite.Role == openai.InviteRoleReader, nil
}

// Resolve the caller's requested role through the project role endpoint. A
// predefined role can have a project-specific ID in the assignment response.
func (r *projectSetupRun) resolveGroupRole() error {
	var resp *http.Response
	role, err := r.org.Projects.Roles.Get(r.ctx, r.result.ProjectID, r.input.GroupRoleID, option.WithResponseInto(&resp))
	if err != nil || !projectSetupHTTPSuccess(resp) {
		return r.failure(resp, "Could not resolve the requested project role. No access changes were made.")
	}
	scopedID := r.input.GroupRoleID + "__api-project__" + r.result.ProjectID
	if role == nil || !projectSetupRoleID(r.cmd, r.result.ProjectID, role.ID) || (role.ID != r.input.GroupRoleID && (!role.PredefinedRole || role.ID != scopedID)) {
		return r.failure(nil, "The project role lookup did not identify the requested role. No access changes were made.")
	}
	r.input.GroupRoleID = role.ID
	return nil
}

func (r *projectSetupRun) group() error {
	svc := r.org.Projects.Groups
	project, group, role := r.result.ProjectID, r.input.GroupID, r.input.GroupRoleID
	var resp *http.Response
	exists := false
	if r.input.ProjectID != "" {
		checked, err := svc.Get(r.ctx, project, group, openai.AdminOrganizationProjectGroupGetParams{}, option.WithResponseInto(&resp))
		if err == nil && projectSetupHTTPSuccess(resp) {
			if checked == nil || checked.GroupID != group || checked.ProjectID != project {
				return r.failure(nil, "The retrieved group did not match the target.")
			}
			exists = true
		} else if resp == nil || resp.StatusCode != http.StatusNotFound {
			return r.failure(resp, "Could not inspect the project's group grant.")
		}
	}
	if !exists {
		resp = nil
		grant, err := svc.New(r.ctx, project, openai.AdminOrganizationProjectGroupNewParams{GroupID: group, Role: role}, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return r.failure(resp, "Could not confirm the group grant.")
		}
		if grant == nil || grant.GroupID != group || grant.ProjectID != project {
			return r.failure(nil, "The grant response did not identify the requested group and project.")
		}
	}
	resp = nil
	checked, err := svc.Roles.Get(r.ctx, project, group, role, option.WithResponseInto(&resp))
	if exists && resp != nil && resp.StatusCode == http.StatusNotFound {
		resp = nil
		grant, err := svc.Roles.New(r.ctx, project, group, openai.AdminOrganizationProjectGroupRoleNewParams{RoleID: role}, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return r.failure(resp, "Could not confirm the group role assignment.")
		}
		if grant == nil || grant.Group.ID != group || grant.Role.ID != role {
			return r.failure(nil, "The assignment response did not match the group and role.")
		}
		resp = nil
		checked, err = svc.Roles.Get(r.ctx, project, group, role, option.WithResponseInto(&resp))
		if err != nil || !projectSetupHTTPSuccess(resp) {
			return r.failure(resp, "Could not verify the group role.")
		}
	} else if err != nil || !projectSetupHTTPSuccess(resp) {
		return r.failure(resp, "Could not verify the group role.")
	}
	if checked == nil || checked.ID != role {
		return r.failure(nil, "The retrieved group role did not match the requested role.")
	}
	r.result.GroupID, r.result.GroupRoleID = group, role
	return nil
}
