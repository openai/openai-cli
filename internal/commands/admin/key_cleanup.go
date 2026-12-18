package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/output"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/urfave/cli/v3"
)

// RegisterAdminKeyCleanup installs the action before subgroup and task aliases clone it.
func RegisterAdminKeyCleanup(root *cli.Command, policy Options) {
	group := root.Command("admin:organization:admin-api-keys")
	if group != nil && group.Command("cleanup") == nil {
		group.Commands = append(group.Commands, keyCleanupCommand(policy, true))
	}
}

func keyCleanupCommand(policy Options, adminKeys bool) *cli.Command {
	scope, example := "project API keys", "org keys cleanup --project-id proj_example"
	if adminKeys {
		scope, example = "organization Admin keys", "admin admin-api-keys cleanup --organization org_example"
	}
	command := &cli.Command{
		Name: "cleanup", Usage: "Review stale " + scope + " or delete one confirmed key.", HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "unused-before", Usage: "Last use strictly before this UTC date (YYYY-MM-DD)", Required: true, OnlyOnce: true},
			&cli.StringFlag{Name: "key-id", Usage: "Review one exact key ID. Required for deletion.", OnlyOnce: true},
			&cli.BoolFlag{Name: "apply", Usage: "Delete the selected key after confirmation and a fresh last-use check"},
			&cli.BoolFlag{Name: "dry-run", Usage: "Show the plan without deleting keys (default)", OnlyOnce: true},
			&cli.BoolFlag{Name: "yes", Usage: "Confirm one deletion for --apply"},
		},
		Metadata: map[string]any{
			CredentialsRequiredMetadata:   true,
			"completion-root-flag-values": map[string][]string{"format": {"auto", "text", "json"}},
			"help-content": clihelp.Content{Description: "Preview keys by their recorded last use. Unknown last use always skips deletion. Review the exact IDs before applying. Each invocation deletes at most one key.",
				Examples: []clihelp.Example{
					{Description: "Review keys with old or unknown last use to find stale keys.", Command: example + " --unused-before 2025-01-01"},
					{Description: "Delete one reviewed stale key.", Command: example + " --unused-before 2025-01-01 --key-id key_example --apply --yes"},
				}},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error { return runKeyCleanup(ctx, cmd, policy, adminKeys) },
	}
	if !adminKeys {
		command.Flags = append([]cli.Flag{&cli.StringFlag{Name: "project-id", Usage: "Exact project ID", Required: true, OnlyOnce: true}}, command.Flags...)
	}
	return command
}

type keyUsageReview struct {
	KeyID      string `json:"key_id"`
	LastUsedAt int64  `json:"last_used_at,omitempty"`
	Status     string `json:"status"`
	createdAt  int64
}

type keyCleanupPlan struct {
	ProjectID      string                `json:"project_id,omitempty"`
	OrganizationID string                `json:"organization_id,omitempty"`
	UnusedBefore   string                `json:"unused_before"`
	Reviewed       []keyUsageReview      `json:"keys"`
	Recent         int                   `json:"recent_keys"`
	Gap            *organizationAuditGap `json:"incomplete,omitempty"`
}

func reviewKeyUsage(id, createdRaw, usedRaw string, cutoff, now int64) keyUsageReview {
	r := keyUsageReview{KeyID: id, Status: "unknown"}
	created, cerr := strconv.ParseInt(createdRaw, 10, 64)
	used, uerr := strconv.ParseInt(usedRaw, 10, 64)
	if cerr != nil || uerr != nil || created <= 0 || used < created || used > now {
		return r
	}
	r.Status, r.LastUsedAt, r.createdAt = "recent", used, created
	if used < cutoff {
		r.Status = "candidate"
	}
	return r
}

func keyUseCutoff(date string, now time.Time) (time.Time, error) {
	cutoff, err := time.Parse(time.DateOnly, date)
	if err != nil || cutoff.After(now) {
		return time.Time{}, &SetupError{message: "--unused-before requires a UTC date on or before today (YYYY-MM-DD).", code: 3}
	}
	return cutoff, nil
}

func runKeyCleanup(ctx context.Context, cmd *cli.Command, policy Options, adminKeys bool) error {
	root := cmd.Root()
	project, keyID := cmd.String("project-id"), cmd.String("key-id")
	validID := func(id string) bool { return auditResourceID(id) && !containsAdminCredential(cmd, id) }
	plan := keyCleanupPlan{ProjectID: project, UnusedBefore: cmd.String("unused-before"), Reviewed: []keyUsageReview{}}
	if !adminKeys && !validID(project) {
		return &SetupError{message: "Provide an exact project ID.", code: 3}
	}
	if configured := root.String("organization"); configured != "" && !validID(configured) {
		return &SetupError{message: "Use an exact organization ID.", code: 3}
	}
	if cmd.Args().Present() || cmd.IsSet("key-id") && !validID(keyID) {
		return &SetupError{message: "Use the named flags and an exact key ID.", code: 3}
	}
	now := time.Now().UTC()
	date := cmd.String("unused-before")
	cutoff, err := keyUseCutoff(date, now)
	if err != nil {
		return err
	}
	apply := cmd.Bool("apply")
	if (apply && (keyID == "" || cmd.Bool("dry-run"))) || (!apply && cmd.Bool("yes")) {
		return &SetupError{message: "Use --apply with one --key-id to delete a key. Use --yes only to confirm --apply.", code: 3}
	}
	format := strings.ToLower(root.String("format"))
	if format == "" || format == "auto" {
		format = "text"
	}
	if format != "text" && format != "json" || root.IsSet("transform") || root.IsSet("raw-output") {
		return &SetupError{message: "Key cleanup supports --format text or json without --transform or --raw-output.", code: 3}
	}
	if apply && !cmd.Bool("yes") {
		stdin, ok := root.Reader.(*os.File)
		if !ok || os.Getenv("CI") != "" || format != "text" || !policy.TextOutput(root) || !policy.IsTerminal(stdin) || !policy.IsTerminal(os.Stderr) || !policy.IsTerminal(root.Writer) {
			return &SetupError{message: "Preview by omitting --apply, or confirm one deletion with --apply --yes.", code: 3}
		}
	}
	// Observe the fully configured request. Flags, headers, and profiles can select
	// the organization. Retain that scope for confirmation and each later request.
	var scopeErr error
	var observed bool
	checkScope := option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		id := req.Header.Get("OpenAI-Organization")
		switch {
		case id == "" && adminKeys:
			scopeErr = &SetupError{message: "Select the exact organization with --organization or OPENAI_ORG_ID.", code: 3}
		case id != "" && !validID(id):
			scopeErr = &SetupError{message: "Use an exact organization ID.", code: 3}
		case root.String("organization") != "" && root.String("organization") != id:
			scopeErr = &SetupError{message: "Organization selections conflict. Use one organization ID for this review.", code: 3}
		case observed && plan.OrganizationID != id:
			scopeErr = &SetupError{message: "Organization selection changed. Start a new review.", code: 3}
		}
		if scopeErr != nil {
			return nil, scopeErr
		}
		observed, plan.OrganizationID = true, id
		return next(req)
	})
	options := []option.RequestOption{checkScope, option.WithMiddleware(checkAuditStatus)}
	if apply {
		// The deletion gets its single-attempt options after the review reads.
		// Keep those connections out of the SDK's shared loopback pool too.
		options = append(options, option.WithMiddleware(requestconfig.CloseLoopbackConnection))
	}
	org, err := orgWorkflowClient(cmd, policy, options...)
	if err != nil {
		return err
	}
	out := output.Writer{Context: ctx, Sink: root.Writer}
	var deleted bool
	if keyID == "" {
		if adminKeys {
			plan.listAdminKeys(ctx, org.AdminAPIKeys, cutoff.Unix(), now.Unix(), validID)
		} else {
			plan.listProjectKeys(ctx, org.Projects.APIKeys, cutoff.Unix(), now.Unix(), validID)
		}
	} else {
		review, err := plan.reviewSelectedKey(ctx, cmd, org, keyID, cutoff.Unix())
		if scopeErr != nil {
			return scopeErr
		}
		if err != nil {
			return err
		}
		plan.Reviewed = append(plan.Reviewed, review)
		if review.Status == "recent" {
			plan.Recent++
		}
		deleted = review.Status == "deleted"
	}
	if scopeErr != nil {
		return scopeErr
	}
	if err := ctx.Err(); err != nil && !deleted {
		return err
	}
	write := func() error {
		if err := writeKeyPlan(out, format, plan); err != nil {
			message := "The CLI could not write the key review. Run the preview again."
			if deleted {
				message = "The API confirmed deletion. The CLI could not write the receipt. Inspect the selected key before retrying."
			}
			// Preserve the failed receipt even if the output consumer closed its pipe.
			return errors.Join(projectSetupFailure(ctx, nil, message), err)
		}
		if plan.Gap != nil {
			return &SetupError{message: "The key inventory is incomplete. Review the report before taking action."}
		}
		return nil
	}
	if root.Writer == os.Stdout {
		return output.StreamToStdout(func(*os.File) error { return write() })
	}
	return write()
}

func (plan *keyCleanupPlan) reviewSelectedKey(ctx context.Context, cmd *cli.Command, org openai.AdminOrganizationService, keyID string, cutoff int64) (keyUsageReview, error) {
	read := func() (keyUsageReview, error) {
		if plan.ProjectID == "" {
			key, err := org.AdminAPIKeys.Get(ctx, keyID)
			if err != nil {
				return keyUsageReview{}, keyReadFailure(ctx, err)
			}
			if key == nil || !key.JSON.ID.Valid() || key.ID != keyID || !key.JSON.Object.Valid() || key.Object != "organization.admin_api_key" {
				return keyUsageReview{}, &SetupError{message: "The API did not identify the selected Admin key. Check the key ID and organization."}
			}
			return reviewKeyUsage(key.ID, key.JSON.CreatedAt.Raw(), key.JSON.LastUsedAt.Raw(), cutoff, time.Now().Unix()), nil
		}
		key, err := org.Projects.APIKeys.Get(ctx, plan.ProjectID, keyID)
		if err != nil {
			return keyUsageReview{}, keyReadFailure(ctx, err)
		}
		if key == nil || !key.JSON.ID.Valid() || key.ID != keyID || !key.JSON.Object.Valid() || key.Object != "organization.project.api_key" {
			return keyUsageReview{}, &SetupError{message: "The API did not identify the selected project key. Check the key ID and project."}
		}
		return reviewKeyUsage(key.ID, key.JSON.CreatedAt.Raw(), key.JSON.LastUsedAt.Raw(), cutoff, time.Now().Unix()), nil
	}
	review, err := read()
	if err != nil {
		return keyUsageReview{}, err
	}
	if !cmd.Bool("apply") {
		return review, nil
	}
	if review.Status != "candidate" {
		return keyUsageReview{}, &SetupError{message: "The key has " + review.Status + " usage and does not qualify for deletion."}
	}
	if !cmd.Bool("yes") {
		prompt := fmt.Sprintf("Permanently delete key %s from %s? Last used %s UTC. [y/N] ", keyID, plan.scope(), time.Unix(review.LastUsedAt, 0).UTC().Format(time.DateTime))
		answer, err := readAdminPrompt(bufio.NewReader(cmd.Root().Reader), os.Stderr, prompt, "The CLI did not delete the key.")
		if err != nil {
			return keyUsageReview{}, err
		}
		if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
			review.Status = "canceled"
			return review, nil
		}
	}
	current, err := read()
	if err != nil {
		return keyUsageReview{}, err
	}
	if current != review {
		return keyUsageReview{}, &SetupError{message: "Key usage changed during review. Run the preview again."}
	}
	opts := requestconfig.ConfirmedMutationOptions(cmd, true)
	var confirmed bool
	if plan.ProjectID == "" {
		receipt, err := org.AdminAPIKeys.Delete(ctx, keyID, opts...)
		confirmed = err == nil && receipt != nil && receipt.ID == keyID && receipt.JSON.ID.Valid() && receipt.JSON.Deleted.Raw() == "true" && receipt.JSON.Object.Valid() && receipt.Object == "organization.admin_api_key.deleted"
	} else {
		receipt, err := org.Projects.APIKeys.Delete(ctx, plan.ProjectID, keyID, opts...)
		confirmed = err == nil && receipt != nil && receipt.ID == keyID && receipt.JSON.ID.Valid() && receipt.JSON.Deleted.Raw() == "true" && receipt.JSON.Object.Valid() && receipt.Object == "organization.project.api_key.deleted"
	}
	if !confirmed {
		return keyUsageReview{}, projectSetupFailure(ctx, nil, "The API did not confirm deletion. Inspect the selected key before retrying.")
	}
	review.Status = "deleted"
	return review, nil
}

func keyReadFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return projectSetupFailure(ctx, nil, "The key read stopped. Run the preview again.")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &SetupError{message: "The key read timed out. Run the preview again.", cause: context.DeadlineExceeded}
	}
	gap := auditRequestFailure(err)
	if gap.Reason == "not_found" {
		return &SetupError{message: "The selected key was not found (HTTP 404). Check the key ID and its scope."}
	}
	return &SetupError{message: "Could not read the selected key. " + auditGapMessage(*gap)}
}

func (plan keyCleanupPlan) scope() string {
	if plan.ProjectID == "" {
		return "organization " + plan.OrganizationID
	}
	if plan.OrganizationID != "" {
		return "project " + plan.ProjectID + " in organization " + plan.OrganizationID
	}
	return "project " + plan.ProjectID + " (organization selected by credential)"
}

func (plan *keyCleanupPlan) listProjectKeys(ctx context.Context, keys openai.AdminOrganizationProjectAPIKeyService, cutoff, now int64, validID func(string) bool, opts ...option.RequestOption) {
	reviews := map[string]keyUsageReview{}
	ids, gap := collectAuditIDs(ctx, plan.ProjectID, validID, func(after string) (*pagination.ConversationCursorPage[openai.ProjectAPIKey], error) {
		params := openai.AdminOrganizationProjectAPIKeyListParams{OwnerProjectAccess: openai.AdminOrganizationProjectAPIKeyListParamsOwnerProjectAccessAny, Limit: openai.Int(100)}
		if after != "" {
			params.After = openai.String(after)
		}
		return keys.List(ctx, plan.ProjectID, params, opts...)
	}, func(key openai.ProjectAPIKey) (string, bool) {
		if !auditProjectMatches(plan.ProjectID, key.JSON.ExtraFields) || !auditString(key.JSON.ID) || !key.JSON.Object.Valid() || key.Object != "organization.project.api_key" {
			return key.ID, false
		}
		reviews[key.ID] = reviewKeyUsage(key.ID, key.JSON.CreatedAt.Raw(), key.JSON.LastUsedAt.Raw(), cutoff, now)
		return key.ID, true
	})
	plan.recordInventory(ids, reviews, gap, "project_api_keys")
}

func (plan *keyCleanupPlan) listAdminKeys(ctx context.Context, keys openai.AdminOrganizationAdminAPIKeyService, cutoff, now int64, validID func(string) bool) {
	reviews := map[string]keyUsageReview{}
	ids, gap := collectAuditPages(ctx, validID, func(after string) auditPage[openai.AdminAPIKey] {
		params := openai.AdminOrganizationAdminAPIKeyListParams{Limit: openai.Int(100)}
		if after != "" {
			params.After = openai.String(after)
		}
		page, err := keys.List(ctx, params)
		if err != nil {
			return auditPage[openai.AdminAPIKey]{gap: auditRequestFailure(err)}
		}
		if page == nil || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
			return auditPage[openai.AdminAPIKey]{gap: &organizationAuditGap{Reason: "invalid_page"}}
		}
		cursor := ""
		if last := len(page.Data) - 1; last >= 0 && page.Data[last].JSON.ID.Valid() && validID(page.Data[last].ID) {
			cursor = page.Data[last].ID
		}
		return auditPage[openai.AdminAPIKey]{records: page.Data, more: page.HasMore, next: cursor}
	}, func(key openai.AdminAPIKey) (string, bool) {
		if !key.JSON.ID.Valid() || !key.JSON.Object.Valid() || key.Object != "organization.admin_api_key" {
			return key.ID, false
		}
		reviews[key.ID] = reviewKeyUsage(key.ID, key.JSON.CreatedAt.Raw(), key.JSON.LastUsedAt.Raw(), cutoff, now)
		return key.ID, true
	})
	plan.recordInventory(ids, reviews, gap, "admin_api_keys")
}

func (plan *keyCleanupPlan) recordInventory(ids []string, reviews map[string]keyUsageReview, gap *organizationAuditGap, stage string) {
	for _, id := range ids {
		review := reviews[id]
		if review.Status == "recent" {
			plan.Recent++
			continue
		}
		plan.Reviewed = append(plan.Reviewed, review)
	}
	if gap != nil {
		gap.ProjectID, gap.Stage = plan.ProjectID, stage
		plan.Gap = gap
	}
}

func writeKeyPlan(out io.Writer, format string, plan keyCleanupPlan) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(plan)
	}
	return writeKeyReview(out, plan, plan.scope(), false)
}

func writeKeyReview(out io.Writer, plan keyCleanupPlan, scope string, audit bool) error {
	if _, err := fmt.Fprintf(out, "Key review · %s\nLast use before %s UTC\n\n", scope, plan.UnusedBefore); err != nil {
		return err
	}
	for _, key := range plan.Reviewed {
		last := "unknown"
		if key.LastUsedAt != 0 {
			last = time.Unix(key.LastUsedAt, 0).UTC().Format(time.RFC3339)
		}
		if _, err := fmt.Fprintf(out, "%s · %s · last use %s\n", key.KeyID, key.Status, last); err != nil {
			return err
		}
	}
	if plan.Gap != nil {
		if audit {
			_, err := fmt.Fprintf(out, "Recent keys in pages read: %d (incomplete)\n", plan.Recent)
			return err
		}
		if _, err := fmt.Fprintln(out, auditGapMessage(*plan.Gap)); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "Recent keys: %d\n", plan.Recent)
	return err
}
