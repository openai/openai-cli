package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/output"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/pagination"
	"github.com/urfave/cli/v3"
)

func projectKeyCleanupCommand(policy Options) *cli.Command {
	return &cli.Command{
		Name: "cleanup", Usage: "Review stale project API keys or delete one confirmed key.", HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "project-id", Usage: "Exact project ID", Required: true, OnlyOnce: true},
			&cli.StringFlag{Name: "unused-before", Usage: "Last use strictly before this UTC date (YYYY-MM-DD)", Required: true, OnlyOnce: true},
			&cli.StringFlag{Name: "key-id", Usage: "Review one exact key ID. Required for deletion.", OnlyOnce: true},
			&cli.BoolFlag{Name: "apply", Usage: "Delete the selected key after confirmation and a fresh last-use check"},
			&cli.BoolFlag{Name: "dry-run", Usage: "Show the plan without deleting keys (default)"},
			&cli.BoolFlag{Name: "yes", Usage: "Confirm one deletion for --apply"},
		},
		Metadata: map[string]any{
			CredentialsRequiredMetadata:   true,
			"completion-root-flag-values": map[string][]string{"format": {"auto", "text", "json"}},
			"help-content": clihelp.Content{Description: "Preview keys by their recorded last use. Unknown last use always skips deletion. Review the exact IDs before applying. Each invocation deletes at most one project key.",
				Examples: []clihelp.Example{
					{Description: "Review keys with old or unknown last use.", Command: "org keys cleanup --project-id proj_example --unused-before 2025-01-01"},
					{Description: "Delete one reviewed stale key.", Command: "org keys cleanup --project-id proj_example --unused-before 2025-01-01 --key-id key_example --apply --yes"},
				}},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error { return runProjectKeyCleanup(ctx, cmd, policy) },
	}
}

type keyUsageReview struct {
	KeyID      string `json:"key_id"`
	LastUsedAt int64  `json:"last_used_at,omitempty"`
	Status     string `json:"status"`
	createdAt  int64
}

type projectKeyPlan struct {
	ProjectID    string                `json:"project_id"`
	UnusedBefore string                `json:"unused_before"`
	Reviewed     []keyUsageReview      `json:"keys"`
	Recent       int                   `json:"recent_keys"`
	Gap          *organizationAuditGap `json:"incomplete,omitempty"`
}

func projectKeyReview(key openai.ProjectAPIKey, cutoff, now int64) keyUsageReview {
	r := keyUsageReview{KeyID: key.ID, Status: "unknown"}
	created, cerr := strconv.ParseInt(key.JSON.CreatedAt.Raw(), 10, 64)
	used, uerr := strconv.ParseInt(key.JSON.LastUsedAt.Raw(), 10, 64)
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

func runProjectKeyCleanup(ctx context.Context, cmd *cli.Command, policy Options) error {
	root := cmd.Root()
	project, keyID := cmd.String("project-id"), cmd.String("key-id")
	validID := func(id string) bool { return auditResourceID(id) && !containsAdminCredential(cmd, id) }
	if cmd.Args().Present() || !validID(project) || cmd.IsSet("key-id") && !validID(keyID) {
		return &SetupError{message: "Provide exact project and key IDs using the named flags.", code: 3}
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
	org, err := orgWorkflowClient(cmd, policy)
	if err != nil {
		return err
	}
	keys := org.Projects.APIKeys
	plan := projectKeyPlan{ProjectID: project, UnusedBefore: date, Reviewed: []keyUsageReview{}}
	out := output.Writer{Context: ctx, Sink: root.Writer}
	var deleted bool
	if keyID == "" {
		plan.list(ctx, keys, cutoff.Unix(), now.Unix(), validID)
	} else {
		review, err := reviewSelectedProjectKey(ctx, cmd, keys, project, keyID, cutoff.Unix())
		if err != nil {
			return err
		}
		plan.Reviewed = append(plan.Reviewed, review)
		if review.Status == "recent" {
			plan.Recent++
		}
		deleted = review.Status == "deleted"
	}
	if err := ctx.Err(); err != nil && !deleted {
		return err
	}
	if err := writeProjectKeyPlan(out, format, plan); err != nil {
		if deleted {
			return fmt.Errorf("the API confirmed deletion, but the CLI could not write the receipt: %w", err)
		}
		return err
	}
	if plan.Gap != nil {
		return fmt.Errorf("key inventory incomplete; review the report before taking action")
	}
	return nil
}

func reviewSelectedProjectKey(ctx context.Context, cmd *cli.Command, keys openai.AdminOrganizationProjectAPIKeyService, project, keyID string, cutoff int64) (keyUsageReview, error) {
	read := func() (keyUsageReview, error) {
		key, err := keys.Get(ctx, project, keyID)
		if err != nil {
			return keyUsageReview{}, fmt.Errorf("could not read the selected key: %s", auditGapMessage(*auditRequestFailure(err)))
		}
		if key == nil || !key.JSON.ID.Valid() || key.ID != keyID || !key.JSON.Object.Valid() || key.Object != "organization.project.api_key" {
			return keyUsageReview{}, fmt.Errorf("the API did not identify the selected project key")
		}
		return projectKeyReview(*key, cutoff, time.Now().Unix()), nil
	}
	review, err := read()
	if err != nil {
		return keyUsageReview{}, err
	}
	if !cmd.Bool("apply") {
		return review, nil
	}
	if review.Status != "candidate" {
		return keyUsageReview{}, fmt.Errorf("the key has %s usage and does not qualify for deletion", review.Status)
	}
	if !cmd.Bool("yes") {
		answer, err := projectSetupPrompt(bufio.NewReader(cmd.Root().Reader), os.Stderr, fmt.Sprintf("Permanently delete key %s from project %s? Last used %s UTC. [y/N] ", keyID, project, time.Unix(review.LastUsedAt, 0).UTC().Format(time.DateTime)))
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
		return keyUsageReview{}, fmt.Errorf("key usage changed during review; run the preview again")
	}
	receipt, err := keys.Delete(ctx, project, keyID, requestconfig.ConfirmedMutationOptions(cmd, true)...)
	if err != nil || receipt == nil || receipt.ID != keyID || !receipt.JSON.ID.Valid() || receipt.JSON.Deleted.Raw() != "true" || !receipt.JSON.Object.Valid() || receipt.Object != "organization.project.api_key.deleted" {
		return keyUsageReview{}, fmt.Errorf("could not verify deletion; inspect the selected key before taking further action")
	}
	review.Status = "deleted"
	return review, nil
}

func (plan *projectKeyPlan) list(ctx context.Context, keys openai.AdminOrganizationProjectAPIKeyService, cutoff, now int64, validID func(string) bool, opts ...option.RequestOption) {
	reviews := map[string]keyUsageReview{}
	ids, gap := collectAuditIDs(ctx, validID, func(after string) (*pagination.ConversationCursorPage[openai.ProjectAPIKey], error) {
		params := openai.AdminOrganizationProjectAPIKeyListParams{OwnerProjectAccess: openai.AdminOrganizationProjectAPIKeyListParamsOwnerProjectAccessAny, Limit: openai.Int(100)}
		if after != "" {
			params.After = openai.String(after)
		}
		return keys.List(ctx, plan.ProjectID, params, opts...)
	}, func(key openai.ProjectAPIKey) (string, bool) {
		if !key.JSON.ID.Valid() || !key.JSON.Object.Valid() || key.Object != "organization.project.api_key" {
			return key.ID, false
		}
		reviews[key.ID] = projectKeyReview(key, cutoff, now)
		return key.ID, true
	})
	for _, id := range ids {
		review := reviews[id]
		if review.Status == "recent" {
			plan.Recent++
			continue
		}
		plan.Reviewed = append(plan.Reviewed, review)
	}
	if gap != nil {
		gap.ProjectID, gap.Stage = plan.ProjectID, "project_api_keys"
		plan.Gap = gap
	}
}

func writeProjectKeyPlan(out io.Writer, format string, plan projectKeyPlan) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(plan)
	}
	if _, err := fmt.Fprintf(out, "Project key review · %s\nLast use before %s UTC\n\n", plan.ProjectID, plan.UnusedBefore); err != nil {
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
		if _, err := fmt.Fprintln(out, auditGapMessage(*plan.Gap)); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "Recent keys: %d\n", plan.Recent)
	return err
}
