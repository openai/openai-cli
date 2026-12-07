package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/pagination"
	"github.com/openai/openai-go/v3/packages/respjson"
	"github.com/urfave/cli/v3"
)

// RegisterOrganizationAudit adds the read-only report after admin routes are assembled.
func RegisterOrganizationAudit(root *cli.Command, defaultRequestOptions func(*cli.Command) []option.RequestOption, prepareRequest func(*cli.Command) ([]option.RequestOption, error)) {
	admin := root.Command("admin")
	if admin == nil || admin.Command("audit") != nil {
		return
	}
	admin.Commands = append(admin.Commands, &cli.Command{
		Name: "audit", Usage: "Check enabled project API keys for owners without project access.", HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "project-id", Usage: "Check only this exact project ID", OnlyOnce: true},
			&cli.BoolFlag{Name: "health", Usage: "Also check project access assignments and project spend alerts"},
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
				Description: "Run an organization health check for enabled project API keys with inactive owners. " +
					"Read every available page for non-archived projects. " +
					"Use --project-id to check one project without listing organization projects. " +
					"Requires an Admin API key with read access to the selected endpoints. The API controls visibility. " +
					"The report records incomplete checks. Exit status 1 indicates incomplete checks. Findings alone return 0. " +
					"Supports --format text or json.",
				Examples: []clihelp.Example{
					{Description: "Review project key findings.", Command: "admin audit"},
					{Description: "Read findings and coverage as JSON.", Command: "admin audit --format json"},
					{Description: "Check project access assignments and spend alerts.", Command: "admin audit --health"},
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
			validID := func(id string) bool {
				return auditResourceID(id) && !containsConfiguredAdminCredential(id, secrets) && !containsAdminCredential(command, id)
			}
			target := command.String("project-id")
			if command.IsSet("project-id") && !validID(target) {
				return &localcommands.LocalError{Message: "--project-id requires a nonempty, literal project ID."}
			}
			health := auditHealthOptions{enabled: command.Bool("health")}
			if command.IsSet("unused-before") {
				cutoff, err := keyUseCutoff(command.String("unused-before"), time.Now())
				if err != nil {
					return err
				}
				health.enabled, health.cutoff = true, cutoff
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
			inherited, alerts := command.Bool("include-inherited"), command.Bool("organization-alerts")
			if inherited && len(health.allowedOwners) == 0 {
				return &localcommands.LocalError{Message: "Use --include-inherited with --allowed-owner USER_ID. Repeat --allowed-owner for each expected owner."}
			}
			options, err := prepareRequest(command)
			if err != nil {
				return err
			}
			client := openai.NewClient(defaultRequestOptions(command)...)
			organizationContext := "unobserved"
			var organizationID string
			if health.enabled || alerts {
				// Compare scoped roles with the outgoing header. Never print its value.
				options = append(options, option.WithMiddleware(checkAuditStatus), option.WithMiddleware(func(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
					organizationContext = "implicit"
					organizationID = r.Header.Get("OpenAI-Organization")
					if organizationID != "" {
						organizationContext = "explicit"
					}
					return next(r)
				}))
			}
			report, projectIDs := auditProjectKeys(ctx, client.Admin.Organization.Projects, options, target, validID, health)
			if alerts && ctx.Err() == nil {
				report.checkOrganizationAlerts(ctx, client.Admin.Organization, validID, options)
			}
			if inherited && ctx.Err() == nil {
				report.checkAdditionalOwners(ctx, client.Admin.Organization, organizationID, projectIDs, health.allowedOwners, validID, options)
			}
			if health.enabled || alerts {
				report.OrganizationContext = organizationContext
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := writeOrganizationAudit(ctx, root.Writer, format, report); err != nil {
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
	Check               string                 `json:"check"`
	Scope               string                 `json:"scope"`
	ProjectID           string                 `json:"project_id,omitempty"`
	ProjectListChecked  *bool                  `json:"project_list_checked,omitempty"`
	ProjectsVisible     *int                   `json:"projects_visible,omitempty"`
	ProjectsChecked     int                    `json:"projects_checked"`
	Findings            []organizationAuditKey `json:"findings"`
	Unknown             []organizationAuditGap `json:"unknown"`
	OrganizationContext string                 `json:"organization_context,omitempty"`
	KeyUsage            *[]keyCleanupPlan      `json:"key_usage,omitempty"`
	UnexpectedOwners    *[]projectOwnerFinding `json:"unexpected_owners,omitempty"`
	Health              *[]projectHealthCheck  `json:"health,omitempty"`
	OrganizationAlerts  string                 `json:"organization_spend_alerts,omitempty"`
	AdditionalOwners    *[]ownerAssignment     `json:"additional_owner_assignments,omitempty"`
}

type organizationAuditKey struct {
	ProjectID string `json:"project_id"`
	KeyID     string `json:"key_id"`
}

type organizationAuditGap struct {
	Stage      string `json:"stage"`
	ProjectID  string `json:"project_id,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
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
	if !health.cutoff.IsZero() {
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
		projectIDs, gap = collectAuditIDs(ctx, validID, func(after string) (*pagination.ConversationCursorPage[openai.Project], error) {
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
		if health.enabled {
			auditProjectHealth(ctx, &report, projects, projectID, opts)
			if !health.cutoff.IsZero() {
				plan := keyCleanupPlan{ProjectID: projectID, UnusedBefore: health.cutoff.Format(time.DateOnly), Reviewed: []keyUsageReview{}}
				plan.listProjectKeys(ctx, projects.APIKeys, health.cutoff.Unix(), time.Now().Unix(), validID, opts...)
				*report.KeyUsage = append(*report.KeyUsage, plan)
				if plan.Gap != nil {
					report.Unknown = append(report.Unknown, *plan.Gap)
				}
			}
			if len(health.allowedOwners) > 0 {
				auditProjectOwners(ctx, &report, projects, projectID, health.allowedOwners, validID, opts)
			}
		}
		keys, gap := collectAuditIDs(ctx, validID, func(after string) (*pagination.ConversationCursorPage[openai.ProjectAPIKey], error) {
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
			return key.ID, key.JSON.ID.Valid() && key.JSON.OwnerProjectAccess.Valid() && key.OwnerProjectAccess == openai.ProjectAPIKeyOwnerProjectAccessInactive
		})
		for _, keyID := range keys {
			report.Findings = append(report.Findings, organizationAuditKey{ProjectID: projectID, KeyID: keyID})
		}
		if gap == nil {
			report.ProjectsChecked++
			continue
		}
		gap.Stage, gap.ProjectID = "project_api_keys", projectID
		report.Unknown = append(report.Unknown, *gap)
	}
	return report, projectIDs
}

func auditProjectRecord(project openai.Project) (string, bool) {
	if !project.JSON.ID.Valid() {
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

func collectAuditIDs[T any](ctx context.Context, validID func(string) bool, fetch func(after string) (*pagination.ConversationCursorPage[T], error), checkRecord func(T) (string, bool)) ([]string, *organizationAuditGap) {
	return collectAuditPages(ctx, validID, func(after string) auditPage[T] {
		page, err := fetch(after)
		if err != nil {
			return auditPage[T]{gap: auditRequestFailure(err)}
		}
		if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
			return auditPage[T]{gap: &organizationAuditGap{Reason: "invalid_page"}}
		}
		cursor := ""
		if page.JSON.LastID.Valid() {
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

// The SDK handles 4xx and 5xx itself, but also decodes 3xx bodies as success.
// Refuse informational or redirect bodies as evidence for an audit or deletion.
func checkAuditStatus(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(r)
	if err == nil && res != nil && (res.StatusCode < 200 || res.StatusCode >= 300 && res.StatusCode < 400) {
		if res.Body != nil {
			_ = res.Body.Close()
		}
		return nil, &openai.Error{StatusCode: res.StatusCode, Request: r, Response: res}
	}
	return res, err
}

func auditRequestFailure(err error) *organizationAuditGap {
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
		}
	}
	return gap
}

func writeOrganizationAudit(ctx context.Context, destination io.Writer, format string, report organizationAudit) error {
	out := output.Writer{Context: ctx, Sink: destination}
	if format == "json" {
		return json.NewEncoder(out).Encode(report)
	}
	if _, err := fmt.Fprintln(out, "Organization audit\n\nEnabled project API keys with inactive owners"); err != nil {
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
		for _, gap := range report.Unknown {
			scope := "Project list"
			if gap.ProjectID != "" {
				scope = "Project " + gap.ProjectID
				if report.Health != nil {
					scope += " · " + strings.ReplaceAll(gap.Stage, "_", " ")
				}
			} else if gap.Stage != "projects" {
				scope = strings.ReplaceAll(gap.Stage, "_", " ")
			}
			if gap.GroupID != "" {
				scope += " · group " + gap.GroupID
			}
			if _, err := fmt.Fprintf(out, "%s · %s\n", scope, auditGapMessage(gap)); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintln(out, "\nCoverage depends on Admin API visibility. Returned keys can be expired.")
	return err
}

func auditGapMessage(gap organizationAuditGap) string {
	switch gap.Reason {
	case "authentication_rejected":
		return "HTTP 401. Check the Admin API key and selected organization."
	case "access_denied":
		return "HTTP 403. Check Admin API read permissions."
	case "not_found":
		if gap.GroupID != "" {
			return "HTTP 404. Confirm the group exists and is visible."
		}
		if gap.Stage == "admin_api_keys" || strings.HasPrefix(gap.Stage, "organization_") {
			return "HTTP 404. Check the selected organization."
		}
		return "HTTP 404. Confirm the project exists and is visible."
	case "pagination_stalled":
		return "The list did not advance. Retry this read."
	case "organization_required":
		return "Use --organization ORG_ID to verify the organization role."
	case "invalid_page", "invalid_record":
		return "The API returned incomplete or invalid data. Retry this read."
	default:
		return "The read failed. Retry this read."
	}
}
