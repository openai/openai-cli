package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	"github.com/openai/openai-cli/internal/commands/costs"
	"github.com/openai/openai-cli/internal/jsonview"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// SummaryGroup keeps the combined view separate from the generated Admin usage routes.
func SummaryGroup(options Options) *cli.Command {
	return &cli.Command{
		Name: "usage", Usage: "Review recent API usage and costs.", HideHelpCommand: true,
		Commands: []*cli.Command{{
			Name: "summary", Usage: "Show completion requests and tokens alongside costs for all activity.", HideHelpCommand: true,
			Metadata: map[string]any{
				admin.CredentialsRequiredMetadata: true,
				"completion-root-flag-values":     map[string][]string{"format": {"auto", "text", "json"}},
				"help-content": clihelp.Content{
					Description: "Requires an organization Admin API key. Reads every page for the last 30 complete UTC days by default. " +
						"The selected project filters both reports. Without a project, totals cover the organization. " +
						"Costs include all activity and can lag behind usage. Use --format json for exact totals and source status.",
					Examples: []clihelp.Example{
						{Description: "Review the last seven complete days", Command: "usage summary --since 7d"},
						{Description: "Summarize one project", Command: "usage summary --project-id proj_example --from 2026-10-01 --to 2026-10-08 --timezone UTC"},
					},
				},
			},
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "since", Usage: "Last N complete UTC days, such as 7d (default 30d)", OnlyOnce: true},
				&cli.StringFlag{Name: "from", Usage: "Inclusive start date, YYYY-MM-DD (requires --to)", OnlyOnce: true},
				&cli.StringFlag{Name: "to", Usage: "Exclusive end date, YYYY-MM-DD (requires --from)", OnlyOnce: true},
				&cli.StringFlag{Name: "timezone", Usage: "Both date boundaries must coincide with midnight UTC", Value: "UTC", OnlyOnce: true},
				&cli.StringFlag{Name: "project-id", Usage: "Filter both reports by one ID matching any selected project", OnlyOnce: true},
			},
			Action: func(ctx context.Context, command *cli.Command) error { return handleSummary(ctx, command, options) },
		}},
	}
}

type summary struct {
	costs.ReportRange
	Organization string            `json:"organization"`
	ProjectID    string            `json:"project_id"`
	Partial      bool              `json:"partial"`
	Completions  completionSummary `json:"completions"`
	Costs        costSummary       `json:"costs"`
}

type completionSummary struct {
	Status       string  `json:"status"`
	Reason       string  `json:"reason,omitempty"`
	Requests     *string `json:"requests"`
	InputTokens  *string `json:"input_tokens"`
	OutputTokens *string `json:"output_tokens"`
}

type costSummary struct {
	Status string          `json:"status"`
	Reason string          `json:"reason,omitempty"`
	Rows   []currencyTotal `json:"rows"`
}

type currencyTotal struct {
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

func handleSummary(parent context.Context, command *cli.Command, policies Options) error {
	root := command.Root()
	if command.Args().Present() {
		return &commands.LocalError{Message: "usage summary takes no positional arguments"}
	}
	format := strings.ToLower(root.String("format"))
	if root.IsSet("transform") || root.IsSet("raw-output") || (format != "" && format != "auto" && format != "text" && format != "json") {
		return &commands.LocalError{Message: "Use --format auto, text, or json with usage summary. Omit --transform and --raw-output."}
	}
	from, to, err := reportDates(command)
	if err != nil {
		return err
	}
	period, err := costs.ParseReportRange(from, to, command.String("timezone"))
	if err != nil {
		return &commands.LocalError{Message: err.Error(), Cause: err}
	}
	selection, _ := request.ConfiguredProjectContext(root)
	result := summary{ReportRange: period, Organization: selection.Organization.Value, ProjectID: selection.Project.Value}
	if command.IsSet("project-id") {
		id := command.String("project-id")
		if id == "" {
			return &commands.LocalError{Message: "--project-id requires a nonempty project ID"}
		}
		if result.ProjectID != "" && id != result.ProjectID {
			return &commands.LocalError{Message: "--project-id conflicts with the selected project. Check --project and any OpenAI-Project header, or omit --project-id."}
		}
		result.ProjectID = id
	}
	secrets := request.ConfiguredCredentials(root, os.LookupEnv)
	for _, id := range []string{result.Organization, result.ProjectID} {
		if strings.TrimSpace(id) != id || request.ContainsCredential(id, secrets) {
			return &commands.LocalError{Message: "Check the organization and project IDs. Supply IDs without credentials or surrounding whitespace."}
		}
	}
	options, err := policies.PrepareRequest(command)
	if err != nil {
		return err
	}
	client := openai.NewClient(policies.DefaultRequestOptions(command)...)
	err = withReportInterrupts(parent, func(ctx context.Context) error {
		return result.collect(ctx, command, client, options, secrets)
	})
	if err != nil {
		return err
	}
	if result.Partial && root.Writer == os.Stdout {
		// A closed consumer must not hide an unavailable source behind SIGPIPE.
		return output.StreamToStdout(func(stdout *os.File) error {
			return result.publish(parent, stdout, format)
		})
	}
	return result.publish(parent, root.Writer, format)
}

func (s summary) publish(ctx context.Context, dest io.Writer, format string) error {
	const unavailable = "Usage and costs are unavailable. Check the selected organization and Admin API key permissions."
	both := s.Completions.Status == "unavailable" && s.Costs.Status == "unavailable"
	if err := s.write(output.Writer{Context: ctx, Sink: dest}, format); err != nil {
		message := "Could not write the usage summary. Check the output file or pipe."
		if s.Partial {
			reason := "Some completion counts are unavailable."
			switch {
			case both:
				reason = unavailable
			case s.Completions.Status == "unavailable":
				reason = "Usage is unavailable."
			case s.Costs.Status == "unavailable":
				reason = "Costs are unavailable."
			}
			message = reason + " " + message
			err = errors.Join(errors.New(reason), err)
		}
		return &commands.LocalError{Message: message, Cause: err}
	}
	if both {
		return &commands.LocalError{Message: unavailable}
	}
	return ctx.Err()
}

func (s *summary) collect(ctx context.Context, command *cli.Command, client openai.Client, options []option.RequestOption, secrets []string) error {
	// Organization endpoints need query filters in addition to the request headers.
	// Ask for project IDs when filtering so a mismatched result cannot enter a total.
	var projects []string
	dimension, group := "", transform.CostByCurrency
	usageOptions := options
	if s.ProjectID != "" {
		projects = []string{s.ProjectID}
		dimension, group = "project_id", transform.CostByProject
		usageOptions = append(slices.Clone(options), option.WithQuery("project_ids[]", s.ProjectID))
	}
	rows, partial, err := readUsage(ctx, client, usageOptions, activities["completions"], dimension, s.StartTime, s.EndTime)
	switch {
	case err != nil:
		reason := activityUnavailable(err)
		if reason == "" {
			return reportReadFailure("completions usage", err)
		}
		s.Completions = completionSummary{Status: "unavailable", Reason: reason}
		s.Partial = true
	case len(rows) == 0:
		zero := "0"
		s.Completions = completionSummary{Status: "no_records", Requests: &zero, InputTokens: &zero, OutputTokens: &zero}
	case len(rows) != 1 || valueOr(rows[0].GroupID, "") != s.ProjectID:
		return &commands.LocalError{Message: "Usage records do not match the selected project. The CLI wrote no summary. " +
			"Check the selected project and --project-id before retrying."}
	default:
		m := rows[0].Metrics
		s.Completions = completionSummary{Status: "complete", Requests: m["num_model_requests"], InputTokens: m["input_tokens"], OutputTokens: m["output_tokens"]}
		if partial {
			s.Completions.Status = "partial"
			s.Partial = true
		}
	}
	s.Costs = costSummary{Status: "complete", Rows: []currencyTotal{}}
	accumulator, err := costs.ReadPeriod(ctx, command, &client, options, projects, group, s.ReportRange)
	if err != nil {
		if reason := activityUnavailable(err); reason != "" {
			s.Costs.Status, s.Costs.Reason = "unavailable", reason
			s.Partial = true
			return nil
		}
		return reportReadFailure("costs", err)
	}
	totals, err := accumulator.Rows(ctx)
	if err != nil {
		return err
	}
	for _, row := range totals {
		if err := ctx.Err(); err != nil {
			return err
		}
		if valueOr(row.Label, "") != s.ProjectID {
			return &commands.LocalError{Message: "Cost records do not match the selected project. The CLI wrote no summary. " +
				"Check the selected project and --project-id before retrying."}
		}
		if request.ContainsReflectedCredential(row.Currency, secrets) {
			return &commands.LocalError{Message: "The Costs API returned an invalid currency. The CLI wrote no summary. " +
				"Check any --base-url or OPENAI_BASE_URL override before retrying."}
		}
		s.Costs.Rows = append(s.Costs.Rows, currencyTotal{Currency: row.Currency, Amount: row.Amount})
	}
	if len(totals) == 0 {
		s.Costs.Status = "no_records"
	}
	return ctx.Err()
}

func (s summary) write(out io.Writer, format string) error {
	if format == "json" {
		data, err := json.Marshal(s)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, jsonview.EscapeTerminalJSON(string(data)))
		return err
	}
	var b strings.Builder
	if s.Organization != "" {
		fmt.Fprintf(&b, "Organization: %s\n", safeCell(s.Organization))
	}
	project := "All projects"
	if s.ProjectID != "" {
		project = safeCell(s.ProjectID)
	}
	fmt.Fprintf(&b, "Project: %s\nPeriod: %s to %s (%s, end exclusive)\n", project, s.From, s.To, safeCell(s.Timezone))
	if s.Partial {
		b.WriteString("Partial summary. Some data is unavailable.\n")
	}
	c := s.Completions
	b.WriteString("\nCompletions\n")
	if c.Status == "unavailable" {
		fmt.Fprintf(&b, "  Unavailable (%s).\n", strings.ReplaceAll(c.Reason, "_", " "))
	} else {
		fmt.Fprintf(&b, "  Requests:      %s\n  Input tokens:  %s\n  Output tokens: %s\n",
			valueOr(c.Requests, "unknown"), valueOr(c.InputTokens, "unknown"), valueOr(c.OutputTokens, "unknown"))
	}
	b.WriteString("\nCost (all activity)\n")
	switch s.Costs.Status {
	case "unavailable":
		fmt.Fprintf(&b, "  Unavailable (%s).\n", strings.ReplaceAll(s.Costs.Reason, "_", " "))
	case "no_records":
		b.WriteString("  No cost records.\n")
	default:
		for _, row := range s.Costs.Rows {
			fmt.Fprintf(&b, "  %s %s\n", safeCell(row.Currency), row.Amount)
		}
	}
	if c.Status != "unavailable" && s.Costs.Status != "unavailable" {
		b.WriteString("\nAll pages fetched.\n")
	}
	_, err := io.WriteString(out, b.String())
	return err
}
