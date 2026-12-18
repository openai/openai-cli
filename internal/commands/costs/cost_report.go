// Package costs reports organization spending by project or line item.
package costs

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	"github.com/openai/openai-cli/internal/commands/reporting"
	"github.com/openai/openai-cli/internal/jsonview"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// Options supplies the shared request policies used for every Costs API page.
type Options struct {
	PrepareRequest        func(*cli.Command) ([]option.RequestOption, error)
	DefaultRequestOptions func(*cli.Command) []option.RequestOption
}

func Register(root *cli.Command, options Options) {
	root.Commands = append(root.Commands, &cli.Command{
		Name: "costs", Usage: "Report organization costs by project or line item.", HideHelpCommand: true,
		Commands: []*cli.Command{{
			Name: "report", Usage: "Total organization costs over a date range.", HideHelpCommand: true,
			DisableSliceFlagSeparator: true,
			Metadata: map[string]any{
				admin.CredentialsRequiredMetadata: true,
				"help-content": clihelp.Content{
					Description: "Requires an organization Admin API key. The Costs API uses whole UTC days. " +
						"Both dates must start at midnight UTC, even with --timezone. Repeat --project-id to filter. " +
						"Terminal reports look up project names when permitted. " +
						"Use --format json or --export csv for IDs and exact amounts.",
					Examples: []clihelp.Example{
						{Description: "Report the last 30 complete UTC days:", Command: "costs report --since 30d"},
						{Description: "Compare the last 30 days with the preceding 30 days:", Command: "costs report --since 30d --compare previous"},
						{Description: "Report one week of project costs:", Command: "costs report --from 2026-10-01 --to 2026-10-08"},
						{Description: "Show which line items contributed to spend:", Command: "costs report --since 30d --group-by line-item"},
					},
				},
			},
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "from", Usage: "Inclusive start date, YYYY-MM-DD (requires --to)", OnlyOnce: true},
				&cli.StringFlag{Name: "to", Usage: "Exclusive end date, YYYY-MM-DD (requires --from)", OnlyOnce: true},
				&cli.StringFlag{Name: "period", Usage: "Use last-month for the previous UTC calendar month", OnlyOnce: true},
				&cli.StringFlag{Name: "since", Usage: "Last N complete UTC days, for example 30d", OnlyOnce: true},
				&cli.StringFlag{Name: "timezone", Usage: "Timezone for both dates. Both local midnights must coincide with midnight UTC.", Value: "UTC", OnlyOnce: true},
				&cli.StringFlag{Name: "compare", Usage: "Compare with the previous equal-length period or YYYY-MM-DD..YYYY-MM-DD", OnlyOnce: true},
				&cli.StringFlag{Name: "group-by", Usage: "Group costs by project or line-item", Value: "project", OnlyOnce: true},
				&cli.StringSliceFlag{Name: "project-id", Usage: "Include only this exact project ID. Repeat for multiple projects."},
				&cli.StringFlag{Name: "export", Usage: "Write CSV to stdout: csv; use without --format", OnlyOnce: true},
			},
			Action: func(ctx context.Context, command *cli.Command) error { return handleCostReport(ctx, command, options) },
		}},
	})
}

type costReport struct {
	ReportRange
	ComparisonPeriod *ReportRange           `json:"comparison_period,omitempty"`
	GroupBy          transform.CostGrouping `json:"group_by"`
	Rows             []transform.CostRow    `json:"rows"`
	totalUnavailable bool
}

func handleCostReport(parent context.Context, command *cli.Command, policies Options) (err error) {
	root := command.Root()
	if command.Args().Present() {
		return &localcommands.LocalError{Message: "cost reports take no positional arguments"}
	}
	format := strings.ToLower(root.String("format"))
	if format == "" || format == "auto" {
		format = "text"
	}
	if root.IsSet("transform") || root.IsSet("raw-output") {
		return &localcommands.LocalError{Message: "cost reports do not support --transform or --raw-output; use --format json"}
	}
	if format != "text" && format != "json" {
		return &localcommands.LocalError{Message: "cost reports support --format auto, text, or json; use --export csv for CSV"}
	}
	if command.IsSet("export") {
		if command.String("export") != "csv" || root.IsSet("format") {
			return &localcommands.LocalError{Message: "use --export csv without --format"}
		}
		format = "csv"
	}
	group := transform.CostGrouping(command.String("group-by"))
	if group != transform.CostByProject && group != transform.CostByLineItem {
		return &localcommands.LocalError{Message: "cost reports support --group-by project or line-item"}
	}
	projects := command.StringSlice("project-id")
	selected := make(map[string]bool, len(projects))
	for _, project := range projects {
		if project == "" {
			return &localcommands.LocalError{Message: "--project-id requires a nonempty project ID"}
		}
		selected[project] = true
	}
	from, to, err := reporting.ResolveDates(command, "")
	if err != nil {
		return &localcommands.LocalError{Message: err.Error(), Cause: err}
	}
	period, err := ParseReportRange(from, to, command.String("timezone"))
	if err != nil {
		return &localcommands.LocalError{Message: err.Error(), Cause: err}
	}
	var comparison *ReportRange
	if command.IsSet("compare") {
		baseline, err := parseComparisonRange(command.String("compare"), period)
		if err != nil {
			return &localcommands.LocalError{Message: err.Error(), Cause: err}
		}
		comparison = &baseline
	}
	options, err := policies.PrepareRequest(command)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	interruptsDone := make(chan struct{})
	go func() {
		defer close(interruptsDone)
		for range interrupts {
			cancel()
		}
	}()
	stop := sync.OnceFunc(func() {
		stopCostReportInterrupts(interrupts, interruptsDone)
	})
	defer func() {
		stop()
		interrupted := ctx.Err() != nil && parent.Err() == nil
		if interrupted && (err == nil || errors.Is(err, context.Canceled)) {
			if err == nil {
				err = ctx.Err()
			}
			err = &costReportInterrupt{err}
		}
	}()
	client := openai.NewClient(policies.DefaultRequestOptions(command)...)
	current, err := ReadPeriod(ctx, command, &client, options, projects, group, period)
	if err != nil {
		return err
	}
	var baseline *transform.CostAccumulator
	if comparison != nil {
		baseline, err = ReadPeriod(ctx, command, &client, options, projects, group, *comparison)
		if err != nil {
			return err
		}
	}
	rows, err := current.RowsComparedTo(ctx, baseline)
	if err != nil {
		if comparison != nil && errors.Is(err, transform.ErrProjectCostExpansion) {
			return &localcommands.LocalError{
				Message: fmt.Sprintf("The difference requires too many additional decimal digits. No report was written.\n"+
					"Inspect each period separately with %s costs report and the same grouping and filters.\n"+
					"Current: --from %s --to %s\nComparison: --from %s --to %s",
					clihelp.DisplayInvocation(root), period.From, period.To, comparison.From, comparison.To),
				Cause: err,
			}
		}
		return &localcommands.LocalError{Message: "Could not total the Costs API amounts exactly. No report was written.", Cause: err}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	secrets := request.ConfiguredCredentials(root, os.LookupEnv)
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The comparison rows include projects present in either period.
		if group == transform.CostByProject && len(selected) > 0 && (row.Label == nil || !selected[*row.Label]) {
			return &localcommands.LocalError{Message: "The Costs API returned a row outside the selected projects. The CLI wrote no report. " +
				"Check --project-id and any --base-url or OPENAI_BASE_URL override before retrying."}
		}
		if request.ReflectsCredential(row.Currency, secrets) ||
			(row.Label != nil && request.ReflectsCredential(*row.Label, secrets)) {
			return &localcommands.LocalError{Message: "The Costs API returned an invalid report label. The CLI wrote no report. " +
				"Check any --base-url or OPENAI_BASE_URL override before retrying."}
		}
	}
	report := costReport{ReportRange: period, ComparisonPeriod: comparison, GroupBy: group, Rows: rows}
	if format == "text" && terminal.IsWriterTerminal(root.Writer) && len(rows) > 0 {
		totals, err := current.CurrencyTotals(ctx, baseline, rows)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		// A cross-project sum can exceed the precision budget even when every
		// individual group fits. Keep the valid rows in that case.
		report.totalUnavailable = err != nil
		var names map[string]string
		if group == transform.CostByProject {
			ids := make(map[string]bool)
			for _, row := range rows {
				if row.Label != nil && *row.Label != "" {
					ids[*row.Label] = true
				}
			}
			names = admin.ReportProjectNames(ctx, command, client.Admin.Organization.Projects, options, ids)
		}
		report.Rows = terminalRows(rows, totals, names)
	}
	// Restore ordinary interrupt handling before a potentially blocked stdout write.
	// The caller's context still controls output; Ctrl+C can terminate a blocked pipe.
	stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeCostReport(parent, root.Writer, format, report); err != nil {
		return &localcommands.LocalError{Message: "Could not write the cost report. Output may be incomplete; check the output file or pipe.", Cause: err}
	}
	return parent.Err()
}

// ReadPeriod collects all Costs pages for the selected projects before exposing any totals.
func ReadPeriod(ctx context.Context, command *cli.Command, client *openai.Client, options []option.RequestOption, projects []string, group transform.CostGrouping, period ReportRange) (*transform.CostAccumulator, error) {
	params := openai.AdminOrganizationUsageCostsParams{
		StartTime: period.StartTime, EndTime: openai.Int(period.EndTime), Limit: openai.Int(180),
		BucketWidth: openai.AdminOrganizationUsageCostsParamsBucketWidth1d,
		ProjectIDs:  projects,
	}
	if group.APIField() != "" {
		params.GroupBy = []string{group.APIField()}
	}
	accumulator := transform.NewCostAccumulator(group, period.StartTime, period.EndTime)
	seen := map[string]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var raw []byte
		var response *http.Response
		requestOptions := append([]option.RequestOption{}, options...)
		requestOptions = append(requestOptions, option.WithResponseBodyInto(&raw), option.WithResponseInto(&response))
		if _, err := client.Admin.Organization.Usage.Costs(ctx, params, requestOptions...); err != nil {
			return nil, err
		}
		if err := reporting.CheckPageStatus("Costs", response); err != nil {
			return nil, err
		}
		more, cursor, err := accumulator.AddPage(ctx, raw)
		if err != nil {
			if errors.Is(err, transform.ErrRepeatedReportBucket) {
				return nil, &localcommands.LocalError{Message: "The Costs API repeated a bucket. To avoid double counting, no report was written.", Cause: err}
			}
			if errors.Is(err, transform.ErrProjectCostExpansion) {
				groupFlag := ""
				if group.APIField() != "" {
					groupFlag = " --group-by " + group.APIField()
				}
				return nil, &localcommands.LocalError{
					Message: fmt.Sprintf("Exact aggregation needs too many additional decimal digits. No report was written.\n"+
						"Inspect raw Costs options:\n%s admin organization usage costs --help\n"+
						"For raw records, use --start-time %d --end-time %d%s --format raw.\n"+
						"Reapply the same project filters and request settings. Each request returns one page; "+
						"pass next_page as --page while has_more is true.", clihelp.DisplayInvocation(command.Root()), period.StartTime, period.EndTime, groupFlag),
					Cause: err,
				}
			}
			return nil, &localcommands.LocalError{Message: "The Costs API returned incomplete or invalid report data. No report was written.", Cause: err}
		}
		if !more {
			break
		}
		if cursor == "" || seen[cursor] {
			return nil, &localcommands.LocalError{Message: "cost report pagination stalled: missing or repeated next_page; no report was written"}
		}
		seen[cursor] = true
		params.Page = openai.String(cursor)
	}
	return accumulator, nil
}

func stopCostReportInterrupts(interrupts chan os.Signal, handled <-chan struct{}) {
	// Stop guarantees no later sends. Drain delivered signals before proceeding.
	signal.Stop(interrupts)
	close(interrupts)
	<-handled
}

type costReportInterrupt struct{ error }

func (e *costReportInterrupt) Unwrap() error { return e.error }
func (e *costReportInterrupt) ExitCode() int { return 130 }

func writeCostReport(ctx context.Context, destination io.Writer, format string, report costReport) error {
	out := output.Writer{Context: ctx, Sink: destination}
	switch format {
	case "json":
		if !terminal.IsWriterTerminal(destination) {
			return json.NewEncoder(out).Encode(report)
		}
		var encoded strings.Builder
		if err := json.NewEncoder(&encoded).Encode(report); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := out.WriteString(jsonview.EscapeTerminalJSON(encoded.String()))
		return err
	case "csv":
		terminalCSV := terminal.IsWriterTerminal(destination)
		csvOut := csv.NewWriter(out)
		columns := []string{report.GroupBy.APIField(), "currency", "amount"}
		if report.ComparisonPeriod != nil {
			columns = append(columns, "comparison_amount", "change")
		}
		if err := csvOut.Write(columns); err != nil {
			return err
		}
		for _, row := range report.Rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			label := ""
			if row.Label != nil {
				label = *row.Label
			}
			label = reporting.CSVText(label)
			currency := reporting.CSVText(row.Currency)
			if terminalCSV {
				label = costReportCell(label)
				currency = costReportCell(currency)
			}
			values := []string{label, currency, row.Amount}
			if report.ComparisonPeriod != nil {
				values = append(values, row.ComparisonAmount, row.Change)
			}
			if err := csvOut.Write(values); err != nil {
				return err
			}
		}
		csvOut.Flush()
		return csvOut.Error()
	default:
		dates := func(period ReportRange) string {
			if terminal.IsWriterTerminal(destination) {
				return reporting.DateRange(period.StartTime, period.EndTime, period.Timezone)
			}
			return fmt.Sprintf("%s to %s %s (end exclusive)", period.From, period.To, period.Timezone)
		}
		if _, err := fmt.Fprintln(out, "Period:", dates(report.ReportRange)); err != nil {
			return err
		}
		if previous := report.ComparisonPeriod; previous != nil {
			if _, err := fmt.Fprintln(out, "Comparison:", dates(*previous)); err != nil {
				return err
			}
		}
		if len(report.Rows) == 0 {
			_, err := io.WriteString(out, "No cost records.\n")
			return err
		}
		if err := writeCostReportTable(ctx, out, report); err != nil {
			return err
		}
		if report.totalUnavailable {
			_, err := io.WriteString(out, "Total unavailable. The combined amount exceeds the exact precision limit.\n")
			return err
		}
		return nil
	}
}

func writeCostReportTable(ctx context.Context, out io.Writer, report costReport) error {
	column, empty := "PROJECT", "(empty project ID)"
	if report.GroupBy == transform.CostByLineItem {
		column, empty = "LINE ITEM", "(empty line item)"
	}
	const maxAlignedWidth = 32
	labelWidth, currencyWidth := len(column), len("CURRENCY")
	amountWidth, comparisonWidth := len("AMOUNT"), len("COMPARISON")
	compare := report.ComparisonPeriod != nil
	for _, row := range report.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if labelWidth < maxAlignedWidth {
			labelWidth = min(maxAlignedWidth, max(labelWidth, ansi.StringWidth(costReportLabel(row, empty))))
		}
		if currencyWidth < maxAlignedWidth {
			currencyWidth = min(maxAlignedWidth, max(currencyWidth, ansi.StringWidth(costReportCell(row.Currency))))
		}
		if compare {
			// Formatted decimals contain only single-column ASCII characters.
			amountWidth = min(maxAlignedWidth, max(amountWidth, len(row.Amount)))
			comparisonWidth = min(maxAlignedWidth, max(comparisonWidth, len(row.ComparisonAmount)))
		}
	}

	// Cap alignment padding, while keeping every cell in full.
	gap := func(columnWidth, cellWidth int) string {
		return strings.Repeat(" ", 2+max(0, columnWidth-cellWidth))
	}
	writeRow := func(label, currency, amount, comparison, change string) error {
		labelGap := gap(labelWidth, ansi.StringWidth(label))
		currencyGap := gap(currencyWidth, ansi.StringWidth(currency))
		if compare {
			_, err := fmt.Fprint(out, label, labelGap, currency, currencyGap, amount, gap(amountWidth, len(amount)),
				comparison, gap(comparisonWidth, len(comparison)), change, "\n")
			return err
		}
		_, err := fmt.Fprint(out, label, labelGap, currency, currencyGap, amount, "\n")
		return err
	}
	if err := writeRow(column, "CURRENCY", "AMOUNT", "COMPARISON", "CHANGE"); err != nil {
		return err
	}
	for _, row := range report.Rows {
		if err := writeRow(costReportLabel(row, empty), costReportCell(row.Currency), row.Amount, row.ComparisonAmount, row.Change); err != nil {
			return err
		}
	}
	return nil
}

func costReportLabel(row transform.CostRow, empty string) string {
	if row.Label == nil {
		return "(unattributed)"
	}
	if *row.Label == "" {
		return empty
	}
	return costReportCell(*row.Label)
}

func costReportCell(value string) string {
	return readable.InlineText(value)
}
