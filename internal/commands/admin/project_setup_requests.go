package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/respjson"
	"github.com/urfave/cli/v3"
)

type projectSetupResult struct {
	Verification []string              `json:"verification,omitempty"`
	Settings     *projectSetupSettings `json:"settings,omitempty"`
	ProjectID    string                `json:"project_id"`
	Name         string                `json:"name,omitempty"`
	Residency    string                `json:"residency,omitempty"`
	UserID       string                `json:"user_id,omitempty"`
	Email        string                `json:"email,omitempty"`
	Role         string                `json:"role,omitempty"`
	InviteID     string                `json:"invite_id,omitempty"`
	InviteStatus string                `json:"invite_status,omitempty"`
	GroupID      string                `json:"group_id,omitempty"`
	GroupRoleID  string                `json:"group_role_id,omitempty"`
}

func (r projectSetupResult) summary() string {
	lines := []string{"Project: " + r.ProjectID}
	if r.Residency != "" {
		lines = append(lines, "Residency: "+r.Residency)
	}
	lines = append(lines, r.Settings.lines()...)
	if r.UserID != "" {
		lines = append(lines, fmt.Sprintf("Verified %s (%s) as %s.", r.Email, r.UserID, r.Role))
	}
	if r.InviteID != "" {
		lines = append(lines, fmt.Sprintf("Invitation %s for %s: %s.", r.InviteID, r.Email, r.InviteStatus))
	}
	if r.GroupID != "" {
		lines = append(lines, fmt.Sprintf("Verified group %s has project role %s.", r.GroupID, r.GroupRoleID))
	}
	if len(r.Verification) > 1 && strings.HasPrefix(r.Verification[0], setupRecoveryPrefix) {
		lines = append(lines, "Verify with the same credentials and connection options")
		for _, step := range r.Verification {
			lines = append(lines, "  "+strings.TrimPrefix(step, setupRecoveryPrefix))
		}
	} else {
		lines = append(lines, r.Verification...)
	}
	return strings.Join(lines, "\n")
}

type projectSetupRun struct {
	ctx             context.Context
	cmd             *cli.Command
	org             openai.AdminOrganizationService
	input           projectSetupInput
	result          projectSetupResult
	inviteAttempted bool
	accessRecovery  string
}

func executeProjectSetup(ctx context.Context, cmd *cli.Command, policy Options, in projectSetupInput) (projectSetupResult, error) {
	opts, _, err := adminSetupRequestOptions(cmd, policy.DefaultRequestOptions)
	if err != nil {
		return projectSetupResult{}, err
	}
	run := projectSetupRun{ctx: ctx, cmd: cmd, org: openai.NewClient(opts...).Admin.Organization, input: in}
	if err := run.project(); err != nil {
		return run.result, err
	}
	if err := run.applySettings(); err != nil {
		return run.result, err
	}
	if in.GroupID != "" {
		if err := run.resolveGroupRole(); err != nil {
			return run.result, err
		}
	}
	if in.Email != "" {
		if in.Invite {
			err = run.invite()
		} else {
			err = run.member()
		}
		if err != nil {
			return run.result, err
		}
	}
	if in.GroupID != "" {
		err = run.group()
	}
	if err == nil {
		run.result.Verification = run.verificationSteps()
	}
	return run.result, err
}

func (r *projectSetupRun) verificationSteps() []string {
	id := " --project-id " + r.result.ProjectID
	var steps []string
	add := func(s string) { steps = append(steps, projectSetupRecovery(r.cmd, s)) }
	add("projects retrieve" + id)
	if s := r.result.Settings; s != nil {
		if s.MonthlySpendLimitCents != nil {
			add("admin projects spend-limit retrieve" + id)
		}
		if s.ModelPermissionMode != "" {
			add("admin projects model-permissions retrieve" + id)
		}
		if len(s.HostedTools) > 0 {
			add("admin projects hosted-tool-permissions retrieve" + id)
		}
		if len(s.RateLimits) > 0 {
			add("projects rate-limits list" + id)
		}
	}
	if r.result.UserID != "" {
		add("admin projects users retrieve" + id + " --user-id " + r.result.UserID)
	}
	if r.result.InviteID != "" {
		add("admin invites retrieve --invite-id " + r.result.InviteID)
	}
	if r.result.GroupID != "" {
		add("org access explain --project " + r.result.ProjectID + " --group-id " + r.result.GroupID)
	}
	return steps
}

// The SDK can decode the first of several JSON values or choose one of
// two conflicting fields. Require one unambiguous response before proceeding.
func checkProjectSetupResponse(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	resp, err := next(req)
	if err == nil && projectSetupHTTPSuccess(resp) && resp.Body != nil {
		resp.Body = auditListBody(req.Context(), resp.Body)
	}
	return resp, err
}

func validSetupProjectScope(projectID string, fields map[string]respjson.Field) bool {
	raw := fields["error"].Raw()
	return (raw == respjson.Omitted || raw == respjson.Null) && auditProjectMatches(projectID, fields)
}

func (r *projectSetupRun) project() error {
	var resp *http.Response
	var project *openai.Project
	var err error
	in := r.input
	opts := []option.RequestOption{option.WithResponseInto(&resp), option.WithMiddleware(checkProjectSetupResponse)}
	if in.ProjectID != "" {
		project, err = r.org.Projects.Get(r.ctx, in.ProjectID, opts...)
	} else {
		params := openai.AdminOrganizationProjectNewParams{Name: in.Name, Residency: openai.ProjectResidency(in.Residency)}
		// Setup disables SDK retries and redirects. Also prevent retries by its HTTP transport.
		opts = append(opts, option.WithMiddleware(requestconfig.WithoutBodyReplay))
		project, err = r.org.Projects.New(r.ctx, params, opts...)
	}
	failure := "Could not confirm the target project. Check the project list before retrying. " + projectSetupRecovery(r.cmd, "projects list")
	complete := resp != nil && (resp.StatusCode == http.StatusOK || in.ProjectID == "" && resp.StatusCode == http.StatusCreated)
	if err != nil || !complete {
		return projectSetupFailure(r.ctx, resp, failure)
	}
	if project == nil || !auditString(project.JSON.ID) || !projectSetupID(r.cmd, project.ID) ||
		!validSetupProjectScope(project.ID, project.JSON.ExtraFields) ||
		(in.ProjectID != "" && project.ID != in.ProjectID) || (in.Name != "" && (!auditString(project.JSON.Name) || project.Name != in.Name)) ||
		project.Object != "organization.project" || project.Status != "active" {
		return &SetupError{message: failure}
	}
	r.result.ProjectID = project.ID
	// Only report validated server data. A name may be null on retrieve.
	if project.Name != "" && projectSetupField(project.Name) && !containsAdminCredential(r.cmd, project.Name) {
		r.result.Name = project.Name
	}
	if in.Residency != "" && string(project.Residency) != in.Residency {
		return r.failure(nil, "The server did not confirm the requested residency. No access changes were made.")
	}
	if project.Residency != "" && projectSetupField(string(project.Residency)) && !containsAdminCredential(r.cmd, string(project.Residency)) {
		r.result.Residency = string(project.Residency)
	}
	return nil
}

func (r *projectSetupRun) failure(resp *http.Response, msg string) error {
	if r.accessRecovery != "" {
		return projectSetupFailure(r.ctx, resp, msg+" "+r.accessRecovery)
	}
	if r.inviteAttempted {
		msg += " Omit --send-first-invite when resuming."
	}
	return projectSetupFailure(r.ctx, resp, msg+" Check project "+r.result.ProjectID+" before resuming with --project-id "+r.result.ProjectID+".")
}

// currentMember verifies an existing membership by stable ID. Project membership
// emails can be redacted, so resolve the organization member before the lookup.
func (r *projectSetupRun) currentMember() (bool, error) {
	var resp *http.Response
	list, err := r.org.Users.List(r.ctx, openai.AdminOrganizationUserListParams{Emails: []string{r.input.Email}}, option.WithResponseInto(&resp))
	if err != nil || !projectSetupHTTPSuccess(resp) {
		return false, r.failure(resp, "Could not look up the organization member.")
	}
	if list != nil && list.JSON.Data.Valid() && list.JSON.HasMore.Valid() && !list.HasMore && len(list.Data) == 0 {
		return false, nil
	}
	if list == nil || !list.JSON.Data.Valid() || !list.JSON.HasMore.Valid() || list.HasMore || len(list.Data) != 1 ||
		!strings.EqualFold(list.Data[0].Email, r.input.Email) || !projectSetupID(r.cmd, list.Data[0].ID) {
		return false, r.failure(nil, "The organization did not identify one matching member.")
	}
	userID := list.Data[0].ID
	resp = nil
	checked, err := r.org.Projects.Users.Get(r.ctx, r.result.ProjectID, userID, option.WithResponseInto(&resp))
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		if r.input.SendFirstInvite {
			return false, r.failure(nil, "This teammate already belongs to the organization. Use projects setup with --project-id and --email to add existing members.")
		}
		return false, nil
	}
	if err != nil || !projectSetupHTTPSuccess(resp) {
		return false, r.failure(resp, "Could not verify existing membership.")
	}
	return true, r.recordMember(checked, userID)
}

func (r *projectSetupRun) member() error {
	in := r.input
	projectID := r.result.ProjectID
	if in.ProjectID != "" {
		found, err := r.currentMember()
		if found || err != nil {
			return err
		}
	}
	var resp *http.Response
	member, err := r.org.Projects.Users.New(r.ctx, projectID, openai.AdminOrganizationProjectUserNewParams{Email: openai.String(in.Email), Role: in.Role}, option.WithResponseInto(&resp))
	if err != nil || !projectSetupHTTPSuccess(resp) {
		return r.failure(resp, "Could not confirm the member assignment.")
	}
	if member == nil || !projectSetupID(r.cmd, member.ID) || !projectSetupMemberMatches(member, in.Email, in.Role) {
		return r.failure(nil, "The assignment response did not confirm the requested member and role.")
	}
	resp = nil
	checked, err := r.org.Projects.Users.Get(r.ctx, projectID, member.ID, option.WithResponseInto(&resp))
	if err != nil || !projectSetupHTTPSuccess(resp) {
		return r.failure(resp, "Could not verify the assigned member.")
	}
	return r.recordMember(checked, member.ID)
}

func (r *projectSetupRun) recordMember(member *openai.ProjectUser, expectedID string) error {
	if member == nil || member.ID != expectedID || !projectSetupMemberMatches(member, r.input.Email, r.input.Role) {
		return r.failure(nil, "The membership does not match the requested role. Inspect it before making changes.")
	}
	r.result.UserID, r.result.Email, r.result.Role = member.ID, r.input.Email, member.Role
	return nil
}

func projectSetupMemberMatches(user *openai.ProjectUser, email, role string) bool {
	// Email can be null in the API response. Verification uses the returned
	// user's ID and role; a populated email must match the submitted address.
	return user.Role == role && (user.Email == "" || strings.EqualFold(user.Email, email)) &&
		(user.Object == "" || user.Object == "organization.project.user")
}

func projectSetupHTTPSuccess(resp *http.Response) bool {
	return resp != nil && resp.StatusCode >= 200 && resp.StatusCode < 300
}

func projectSetupID(cmd *cli.Command, id string) bool {
	// The server supplies the ID used in the next path and in recovery text.
	// Reject path delimiters, shell syntax, controls and reflected credentials.
	if id == "" || containsAdminCredential(cmd, id) {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// A copied command cannot recover explicit credentials and connection flags. In
// that case, give just the subcommand to use with the same global options.
const setupRecoveryPrefix = "With the same credentials and connection options, run the subcommand: "

func projectSetupRecovery(cmd *cli.Command, subcommand string) string {
	options, omit := requestconfig.NextCommandOptions(cmd.Root())
	if omit || len(options) != 0 {
		return setupRecoveryPrefix + subcommand
	}
	return "Run: openai " + subcommand
}

func projectSetupFailure(ctx context.Context, resp *http.Response, recovery string) error {
	// Server bodies, HTTP errors and cancellation causes can reflect credentials.
	// Keep only the status code and the safe operation-specific recovery advice.
	failure := &SetupError{message: recovery}
	if resp != nil {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			failure.message = "The server rejected the credential (HTTP 401). Check your Admin key. " + recovery
		case http.StatusForbidden:
			failure.message = "The server denied access (HTTP 403). Check the selected organization and your admin permissions. " + recovery
		default:
			failure.message = fmt.Sprintf("HTTP %d. %s", resp.StatusCode, recovery)
		}
	}
	if ctx.Err() != nil {
		failure.cause = ctx.Err()
		if errors.Is(failure.cause, context.Canceled) {
			failure.code = 130
			if errors.Is(context.Cause(ctx), errAdminSetupTerminated) {
				failure.code = 143
			}
		}
	}
	return failure
}
