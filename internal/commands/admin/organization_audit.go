package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/inventory"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/openai/openai-go/v4/packages/respjson"
	"github.com/urfave/cli/v3"
)

// RegisterOrganizationAudit adds the read-only report after admin routes are assembled.
func RegisterOrganizationAudit(root *cli.Command, defaultRequestOptions func(*cli.Command) []option.RequestOption, prepareRequest func(*cli.Command) ([]option.RequestOption, error)) {
	admin := root.Command("admin")
	if admin == nil || admin.Command("audit") != nil {
		return
	}
	admin.Commands = append(admin.Commands, &cli.Command{
		Name: "audit", Usage: "Find project API keys whose owners lack access. Review project health with --health.", HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "project-id", Usage: "Check only this exact project ID", OnlyOnce: true},
			&cli.BoolFlag{Name: "health", Usage: "Also check project access assignments and project spend alerts"},
			&cli.BoolFlag{Name: "empty-projects", Usage: "Include health checks and look for API keys, files and vector stores. Storage needs a matching project API key."},
			&cli.StringSliceFlag{Name: "review-permission", Usage: "Include health checks and flag an exact permission on project user and group roles. Repeat for more permissions."},
			&cli.StringFlag{Name: "unused-before", Usage: "Also review keys last used before YYYY-MM-DD (UTC)", OnlyOnce: true},
			&cli.StringSliceFlag{Name: "allowed-owner", Usage: "Flag project owners outside this list of exact user IDs. Repeat to allow more owners."},
			&cli.BoolFlag{Name: "include-inherited", Usage: "With --allowed-owner, also check organization owners and members of owner groups"},
			&cli.BoolFlag{Name: "organization-alerts", Usage: "Check for an organization spend alert separately from project alerts"},
		},
		Metadata: map[string]any{
			CredentialsRequiredMetadata:   true,
			"completion-root-flag-values": map[string][]string{"format": {"auto", "text", "json"}},
			"help-content": clihelp.Content{
				CompactNote: "Use an Admin API key with read access. Add --organization-alerts to check organization spend alerts. " +
					"Use --format json in scripts. Incomplete checks return 1. Findings alone return 0.",
				Description: "Find project API keys with inactive owners. The audit only reads data. " +
					"Read every available page for non-archived projects. " +
					"Use --project-id to check one project without listing organization projects. " +
					"Requires an Admin API key with read access to the selected endpoints. The API controls visibility. " +
					"The report records incomplete checks. Exit status 1 indicates incomplete checks. Findings alone return 0. " +
					"Supports --format text or json.",
				Examples: []clihelp.Example{
					{Description: "Review project key findings.", Command: "admin audit"},
					{Description: "Read findings and coverage as JSON.", Command: "admin audit --format json"},
					{Description: "Check project access assignments and spend alerts.", Command: "admin audit --health"},
					{Description: "Check visible resources and compare spend alerts.", Command: "admin audit --empty-projects --organization-alerts"},
					{Description: "Review a project permission, including custom roles.", Command: "admin audit --project-id proj_example --review-permission api.organization.projects.api_keys.write"},
					{Description: "Check one project.", Command: "admin audit --project-id proj_example"},
					{Description: "Compare project and organization alerts.", Command: "admin audit --health --organization-alerts"},
					{Description: "Check owner assignments, including group grants.", Command: "admin audit --project-id proj_example --allowed-owner user_example --include-inherited"},
				},
			},
		},
		Action: func(ctx context.Context, command *cli.Command) error {
			if command.Args().Present() {
				return &localcommands.LocalError{Message: "Admin audit takes no positional arguments."}
			}
			root := command.Root()
			format := strings.ToLower(root.String("format"))
			if format == "" || format == "auto" {
				format = "text"
			}
			if (format != "text" && format != "json") || root.IsSet("transform") || root.IsSet("raw-output") {
				return &localcommands.LocalError{Message: "Admin audit supports --format text or json without --transform or --raw-output."}
			}
			secrets := request.ConfiguredCredentials(root, os.LookupEnv)
			// Check both inherited and overridden values before using IDs in requests
			// or printing them in a follow-up command.
			lines := root.StringSlice("header")
			inherited := os.Getenv("OPENAI_CUSTOM_HEADERS")
			secrets = request.AppendPrivateHeaderValues(secrets, lines, inherited)
			selection, _ := request.ConfiguredProjectContext(root)
			secrets = append(secrets, selection.Organization.Value)
			for _, line := range append(slices.Clone(lines), strings.Split(inherited, "\n")...) {
				name, value, _ := strings.Cut(line, ":")
				if request.IsGatewayCredentialHeader(name) {
					secrets = append(secrets, strings.Fields(value)...)
				}
			}
			validID := func(id string) bool {
				return auditResourceID(id) && !containsConfiguredAdminCredential(id, secrets) && !containsAdminCredential(command, id)
			}
			target := command.String("project-id")
			if command.IsSet("project-id") && !validID(target) {
				return &localcommands.LocalError{Message: "--project-id requires a nonempty, literal project ID."}
			}
			health := auditHealthOptions{enabled: command.Bool("health"), inherited: command.Bool("include-inherited")}
			if command.Bool("empty-projects") {
				health.enabled = true
				health.storage = func(ctx context.Context, projectID string) []inventory.StorageCheck {
					return inventory.CheckStorage(ctx, command, inventory.Options{DefaultRequestOptions: defaultRequestOptions}, projectID)
				}
			}
			if command.IsSet("review-permission") {
				health.permissions = make(map[string]bool)
				for _, permission := range command.StringSlice("review-permission") {
					if !validID(permission) {
						return &localcommands.LocalError{Message: "--review-permission requires an exact permission ID."}
					}
					health.permissions[permission] = true
				}
				if len(health.permissions) == 0 {
					return &localcommands.LocalError{Message: "--review-permission requires an exact permission ID."}
				}
				health.enabled = true
			}
			if command.IsSet("unused-before") {
				cutoff, err := keyUseCutoff(command.String("unused-before"), time.Now())
				if err != nil {
					return err
				}
				health.enabled, health.cutoff = true, &cutoff
			}
			if command.IsSet("allowed-owner") {
				owners := command.StringSlice("allowed-owner")
				if len(owners) == 0 {
					return &localcommands.LocalError{Message: "--allowed-owner requires an exact user ID."}
				}
				health.allowedOwners = make(map[string]bool, len(owners))
				for _, id := range owners {
					if !validID(id) {
						return &localcommands.LocalError{Message: "--allowed-owner requires exact user IDs."}
					}
					health.allowedOwners[id] = true
				}
				health.enabled = true
			}
			alerts := command.Bool("organization-alerts")
			if health.inherited && len(health.allowedOwners) == 0 {
				return &localcommands.LocalError{Message: "Use --include-inherited with --allowed-owner USER_ID. Repeat --allowed-owner for each expected owner."}
			}
			options, err := prepareRequest(command)
			if err != nil {
				return err
			}
			headers, err := request.Headers(root)
			if err != nil {
				return &localcommands.LocalError{Message: "Check the request headers for this audit."}
			}
			inheritedHeaders := request.EnvironmentHeaders(os.Getenv("OPENAI_CUSTOM_HEADERS"))
			for _, source := range []http.Header{headers, inheritedHeaders} {
				for name := range source {
					if request.IsRouteOverrideHeader(name) {
						return &localcommands.LocalError{Message: "Remove method or route override headers before running a read-only audit."}
					}
				}
			}
			client := openai.NewClient(defaultRequestOptions(command)...)
			organizationContext := "unobserved"
			var organizationID string
			// Compare scoped roles with the outgoing header. Never print its value.
			options = append(options, option.WithHTTPClient(request.DiagnosticClient(root)), option.WithMiddleware(checkAuditStatus), option.WithMiddleware(func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
				organizationContext = "implicit"
				organizationID = r.Header.Get("OpenAI-Organization")
				if organizationID != "" {
					organizationContext = "explicit"
				}
				res, err := next(r)
				if err == nil && res != nil && res.StatusCode == http.StatusOK && res.Body != nil {
					res.Body = auditListBody(r.Context(), res.Body)
				}
				return res, err
			}))
			report, projectIDs := auditProjectKeys(ctx, client.Admin.Organization.Projects, options, target, validID, health)
			report.authorizationOverride = headers.Values("Authorization") != nil || inheritedHeaders.Values("Authorization") != nil
			if alerts && ctx.Err() == nil {
				report.checkOrganizationAlerts(ctx, client.Admin.Organization, validID, options)
			}
			if health.inherited && ctx.Err() == nil {
				report.checkAdditionalOwners(ctx, client.Admin.Organization, organizationID, projectIDs, health, validID, options)
			}
			if format == "text" || health.enabled || alerts {
				report.OrganizationContext = organizationContext
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := writeOrganizationAudit(ctx, root, format, report); err != nil {
				return &localcommands.LocalError{Message: "Could not write the organization audit. Check the output file or pipe.", Cause: err}
			}
			if len(report.Unknown) > 0 {
				return &localcommands.LocalError{Message: "Organization audit incomplete. Review the checks marked unknown in the report."}
			}
			return ctx.Err()
		},
	})
}

type organizationAudit struct {
	Check                 string                 `json:"check"`
	Scope                 string                 `json:"scope"`
	ProjectID             string                 `json:"project_id,omitempty"`
	ProjectListChecked    *bool                  `json:"project_list_checked,omitempty"`
	ProjectsVisible       *int                   `json:"projects_visible,omitempty"`
	ProjectsChecked       int                    `json:"projects_checked"`
	Findings              []organizationAuditKey `json:"findings"`
	Unknown               []organizationAuditGap `json:"unknown"`
	OrganizationContext   string                 `json:"organization_context,omitempty"`
	KeyUsage              *[]keyCleanupPlan      `json:"key_usage,omitempty"`
	UnexpectedOwners      *[]projectOwnerFinding `json:"unexpected_owners,omitempty"`
	Health                *[]projectHealthCheck  `json:"health,omitempty"`
	OrganizationAlerts    string                 `json:"organization_spend_alerts,omitempty"`
	AdditionalOwners      *[]ownerAssignment     `json:"additional_owner_assignments,omitempty"`
	Resources             *[]projectResources    `json:"project_resources,omitempty"`
	PermissionFindings    *[]permissionFinding   `json:"permission_findings,omitempty"`
	projectGroups         map[string][]string
	authorizationOverride bool
}

type organizationAuditKey struct {
	ProjectID string `json:"project_id"`
	KeyID     string `json:"key_id"`
}

type organizationAuditGap struct {
	Stage      string `json:"stage"`
	ProjectID  string `json:"project_id,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
	UserID     string `json:"user_id,omitempty"`
	Reason     string `json:"reason"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

func auditProjectKeys(ctx context.Context, projects openai.AdminOrganizationProjectService, opts []option.RequestOption, target string, validID func(string) bool, health auditHealthOptions) (organizationAudit, []string) {
	report := organizationAudit{
		Check: "inactive_project_key_owner", Scope: "visible_non_archived_projects",
		Findings: []organizationAuditKey{}, Unknown: []organizationAuditGap{},
	}
	if health.enabled {
		report.Health = &[]projectHealthCheck{}
	}
	if health.inherited {
		report.projectGroups = make(map[string][]string)
	}
	if health.storage != nil {
		report.Resources = &[]projectResources{}
	}
	if len(health.permissions) > 0 {
		report.PermissionFindings = &[]permissionFinding{}
	}
	if health.cutoff != nil {
		report.KeyUsage = &[]keyCleanupPlan{}
	}
	if len(health.allowedOwners) > 0 {
		report.UnexpectedOwners = &[]projectOwnerFinding{}
	}
	projectIDs := []string{target}
	if target != "" {
		report.Scope, report.ProjectID = "selected_project", target
	} else {
		var gap *organizationAuditGap
		projectIDs, gap = collectAuditIDs(ctx, "", validID, func(after string) (*pagination.ConversationCursorPage[openai.Project], error) {
			params := openai.AdminOrganizationProjectListParams{IncludeArchived: openai.Bool(false), Limit: openai.Int(100)}
			if after != "" {
				params.After = openai.String(after)
			}
			return projects.List(ctx, params, opts...)
		}, auditProjectRecord)
		visible, complete := len(projectIDs), gap == nil
		report.ProjectsVisible, report.ProjectListChecked = &visible, &complete
		if gap != nil {
			gap.Stage = "projects"
			report.Unknown = append(report.Unknown, *gap)
		}
	}
	for _, projectID := range projectIDs {
		if ctx.Err() != nil {
			break
		}
		var access string
		if health.enabled {
			access = auditProjectHealth(ctx, &report, projects, projectID, opts, health, validID)
		}
		var plan *keyCleanupPlan
		if health.cutoff != nil {
			plan = &keyCleanupPlan{ProjectID: projectID, UnusedBefore: health.cutoff.Format(time.DateOnly), Reviewed: []keyUsageReview{}}
			plan.listProjectKeys(ctx, projects.APIKeys, health.cutoff.Unix(), time.Now().Unix(), validID, opts...)
			*report.KeyUsage = append(*report.KeyUsage, *plan)
			if plan.Gap != nil {
				plan.Gap.Stage = "project_key_inventory"
				report.Unknown = append(report.Unknown, *plan.Gap)
			}
		}
		keys, gap := collectAuditIDs(ctx, projectID, validID, func(after string) (*pagination.ConversationCursorPage[openai.ProjectAPIKey], error) {
			params := openai.AdminOrganizationProjectAPIKeyListParams{
				OwnerProjectAccess: openai.AdminOrganizationProjectAPIKeyListParamsOwnerProjectAccessInactive,
				Limit:              openai.Int(100),
			}
			if after != "" {
				params.After = openai.String(after)
			}
			return projects.APIKeys.List(ctx, projectID, params, opts...)
		}, func(key openai.ProjectAPIKey) (string, bool) {
			// Require the record to agree with the requested filter. The key's
			// credential status is independent of the owner's project access.
			validType := key.JSON.Object.Raw() == respjson.Omitted || key.JSON.Object.Valid() && key.Object == "organization.project.api_key"
			return key.ID, validType && auditProjectMatches(projectID, key.JSON.ExtraFields) && auditString(key.JSON.ID) && key.JSON.OwnerProjectAccess.Valid() && key.OwnerProjectAccess == openai.ProjectAPIKeyOwnerProjectAccessInactive
		})
		for _, keyID := range keys {
			report.Findings = append(report.Findings, organizationAuditKey{ProjectID: projectID, KeyID: keyID})
		}
		if gap == nil {
			report.ProjectsChecked++
		} else {
			gap.Stage, gap.ProjectID = "project_api_keys", projectID
			report.Unknown = append(report.Unknown, *gap)
		}
		if health.storage != nil && ctx.Err() == nil {
			keyStatus := "missing"
			switch {
			case len(keys) > 0 || plan != nil && (plan.Recent > 0 || len(plan.Reviewed) > 0):
				keyStatus = "present"
			case gap != nil || plan != nil && plan.Gap != nil:
				keyStatus = "unknown"
			case plan == nil:
				keyStatus = report.checkProjectKeyPresence(ctx, projects.APIKeys, projectID, validID, opts)
			}
			report.recordResources(projectID, access, keyStatus, health.storage(ctx, projectID))
		}
	}
	return report, projectIDs
}

// An empty inactive-owner list cannot rule out keys owned by active users.
// Assignments alone say nothing about project resources.
func (report *organizationAudit) checkProjectKeyPresence(ctx context.Context, keys openai.AdminOrganizationProjectAPIKeyService, id string, validID func(string) bool, opts []option.RequestOption) string {
	page, err := keys.List(ctx, id, openai.AdminOrganizationProjectAPIKeyListParams{
		OwnerProjectAccess: openai.AdminOrganizationProjectAPIKeyListParamsOwnerProjectAccessAny,
		Limit:              openai.Int(1),
	}, opts...)
	present, gap := cursorPresence(id, page, err, func(key openai.ProjectAPIKey) bool {
		return auditProjectMatches(id, key.JSON.ExtraFields) && auditString(key.JSON.ID) && validID(key.ID) && key.JSON.Object.Valid() && key.Object == "organization.project.api_key"
	})
	if gap != nil {
		gap.Stage, gap.ProjectID = "project_key_inventory", id
		report.Unknown = append(report.Unknown, *gap)
		return "unknown"
	}
	if present {
		return "present"
	}
	return "missing"
}

func auditProjectRecord(project openai.Project) (string, bool) {
	if !auditString(project.JSON.ID) {
		return project.ID, false
	}
	if project.JSON.Object.Raw() != respjson.Omitted && (!project.JSON.Object.Valid() || project.Object != "organization.project") {
		return project.ID, false
	}
	switch project.JSON.Status.Raw() {
	case respjson.Omitted, respjson.Null:
		return project.ID, true
	default:
		return project.ID, project.JSON.Status.Valid() && project.Status == "active"
	}
}

func collectAuditIDs[T any](ctx context.Context, projectID string, validID func(string) bool, fetch func(after string) (*pagination.ConversationCursorPage[T], error), checkRecord func(T) (string, bool)) ([]string, *organizationAuditGap) {
	return collectAuditPages(ctx, validID, func(after string) auditPage[T] {
		page, err := fetch(after)
		if err != nil {
			return auditPage[T]{gap: auditRequestFailure(err)}
		}
		if !validAuditCursorPage(projectID, page) {
			return auditPage[T]{gap: &organizationAuditGap{Reason: "invalid_page"}}
		}
		cursor := ""
		if auditString(page.JSON.LastID) {
			cursor = page.LastID
		}
		return auditPage[T]{records: page.Data, more: page.HasMore, next: cursor}
	}, checkRecord)
}

type auditPage[T any] struct {
	records []T
	more    bool
	next    string
	gap     *organizationAuditGap
}

func collectAuditPages[T any](ctx context.Context, validID func(string) bool, fetch func(string) auditPage[T], checkRecord func(T) (string, bool)) ([]string, *organizationAuditGap) {
	var ids []string
	seenIDs := map[string]bool{}
	invalidIDs := map[string]bool{}
	seenCursors := map[string]bool{}
	var after string
	var invalidRecord bool
	var gap *organizationAuditGap
	for ctx.Err() == nil {
		page := fetch(after)
		if page.gap != nil {
			gap = page.gap
			break
		}
		for _, record := range page.records {
			id, eligible := checkRecord(record)
			if !validID(id) {
				invalidRecord = true
				continue
			}
			if !eligible || seenIDs[id] {
				invalidRecord = true
				invalidIDs[id] = true
				continue
			}
			seenIDs[id] = true
			ids = append(ids, id)
		}
		if !page.more {
			break
		}
		if page.next == "" || seenCursors[page.next] {
			gap = &organizationAuditGap{Reason: "pagination_stalled"}
			break
		}
		after = page.next
		seenCursors[after] = true
	}
	if gap == nil && invalidRecord {
		gap = &organizationAuditGap{Reason: "invalid_record"}
	}
	return slices.DeleteFunc(ids, func(id string) bool { return invalidIDs[id] }), gap
}

// The report reuses project IDs as URL path segments. Treat resource IDs as opaque.
func auditResourceID(id string) bool {
	if id == "" || id == "." || id == ".." || strings.HasPrefix(strings.ToLower(id), "sk-") {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_-.~", c)) {
			return false
		}
	}
	return true
}

func auditRequestFailure(err error) *organizationAuditGap {
	if errors.Is(err, errInvalidAuditPage) {
		return &organizationAuditGap{Reason: "invalid_page"}
	}
	gap := &organizationAuditGap{Reason: "request_failed"}
	var failure *openai.Error
	if errors.As(err, &failure) {
		gap.HTTPStatus = failure.StatusCode
		switch gap.HTTPStatus {
		case 401:
			gap.Reason = "authentication_rejected"
		case 403:
			gap.Reason = "access_denied"
		case 404:
			gap.Reason = "not_found"
		case http.StatusMethodNotAllowed, http.StatusNotImplemented:
			gap.Reason = "unsupported"
		}
	}
	return gap
}

func writeOrganizationAudit(ctx context.Context, root *cli.Command, format string, report organizationAudit) error {
	out := output.Writer{Context: ctx, Sink: root.Writer}
	if format == "json" {
		return json.NewEncoder(out).Encode(report)
	}
	coverage := "complete for requested checks"
	if len(report.Unknown) > 0 {
		coverage = "partial"
	}
	if _, err := fmt.Fprintf(out, "Organization audit\nCoverage: %s\nOrganization selection: %s\n\nProject API keys with inactive owners\n", coverage, report.OrganizationContext); err != nil {
		return err
	}
	if report.ProjectID != "" {
		status := "unknown"
		if report.ProjectsChecked == 1 {
			status = "complete"
		}
		if _, err := fmt.Fprintf(out, "Selected project: %s\nProject key check: %s\n\n", report.ProjectID, status); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(out, "Projects checked: %d of %d visible\n\n", report.ProjectsChecked, *report.ProjectsVisible); err != nil {
		return err
	}
	if len(report.Findings) == 0 {
		if _, err := fmt.Fprintln(out, "The API returned no matching keys in the pages read."); err != nil {
			return err
		}
	} else {
		for _, finding := range report.Findings {
			if _, err := fmt.Fprintf(out, "Project %s · key %s\n", finding.ProjectID, finding.KeyID); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(out, "\nReview each key in project settings before deciding whether to revoke it."); err != nil {
			return err
		}
	}
	if report.Health != nil {
		if err := writeProjectHealth(out, report); err != nil {
			return err
		}
	}
	if err := report.writeAdditionalChecks(out); err != nil {
		return err
	}
	if len(report.Unknown) != 0 {
		if _, err := fmt.Fprintln(out, "\nUnknown checks"); err != nil {
			return err
		}
		explainInheritedAccess := false
		for _, gap := range report.Unknown {
			scope := "Project list"
			if gap.ProjectID != "" {
				scope = "Project " + gap.ProjectID
				if gap.projectUserRolesNotFound() {
					explainInheritedAccess = true
				} else if report.Health != nil {
					scope += " · " + strings.ReplaceAll(gap.Stage, "_", " ")
				}
			} else if gap.Stage != "projects" {
				scope = strings.ReplaceAll(gap.Stage, "_", " ")
			}
			if gap.UserID != "" {
				scope += " · user " + gap.UserID
			}
			if gap.GroupID != "" {
				scope += " · group " + gap.GroupID
			}
			if _, err := fmt.Fprintf(out, "%s · %s\n", scope, auditGapMessage(gap)); err != nil {
				return err
			}
		}
		if explainInheritedAccess {
			if _, err := fmt.Fprintln(out, "\nUsers can inherit access from their organization. The API may list them without returning their project roles."); err != nil {
				return err
			}
		}
	}
	if _, err := fmt.Fprintln(out, "\nCoverage depends on Admin API visibility. Returned keys can be expired.\nNo resources changed."); err != nil {
		return err
	}
	return report.writeNextCommands(ctx, root, out)
}

func (gap organizationAuditGap) projectUserRolesNotFound() bool {
	return gap.Stage == "project_user_permissions" && gap.Reason == "not_found"
}

func auditGapMessage(gap organizationAuditGap) string {
	if gap.projectUserRolesNotFound() {
		return "HTTP 404. The CLI could not verify all project permissions."
	}
	if gap.Stage == "project_files" || gap.Stage == "project_vector_stores" {
		switch gap.Reason {
		case "project_credential_required":
			return "Set OPENAI_API_KEY to a separate project API key to check storage."
		case "project_context_conflict":
			return "Match the project settings to this project before checking storage."
		case "unsupported_context":
			return "Check the project ID, remove credential header overrides and disable debug capture."
		case "authentication_rejected", "access_denied":
			return fmt.Sprintf("HTTP %d. Check the project API key and its storage read permissions.", gap.HTTPStatus)
		}
	}
	switch gap.Reason {
	case "authentication_rejected":
		return "HTTP 401. Check the Admin API key and selected organization."
	case "access_denied":
		return "HTTP 403. Check Admin API read permissions."
	case "not_found":
		if strings.HasSuffix(gap.Stage, "_spend_alerts") {
			return "HTTP 404. Check the selected scope and spend alert availability."
		}
		if gap.GroupID != "" {
			return "HTTP 404. Confirm the group exists and is visible."
		}
		if gap.Stage == "admin_api_keys" || strings.HasPrefix(gap.Stage, "organization_") {
			return "HTTP 404. Check the selected organization."
		}
		return "HTTP 404. Confirm the project exists and is visible."
	case "unsupported":
		return fmt.Sprintf("HTTP %d. This endpoint does not support the requested read.", gap.HTTPStatus)
	case "pagination_stalled":
		return "The list did not advance. Retry this read."
	case "organization_required":
		return "Use --organization ORG_ID to verify the organization role."
	case "invalid_page", "invalid_record":
		return "The API returned incomplete or invalid data. Retry this read."
	default:
		if gap.HTTPStatus != 0 {
			return fmt.Sprintf("HTTP %d. The read failed. Retry this read.", gap.HTTPStatus)
		}
		return "The read failed. Retry this read."
	}
}
