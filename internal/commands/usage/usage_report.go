// Package usage reports organization usage by an API-supported dimension.
package usage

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
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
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

// Options supplies the application's existing Admin request policy.
type Options struct {
	PrepareRequest        func(*cli.Command) ([]option.RequestOption, error)
	DefaultRequestOptions func(*cli.Command) []option.RequestOption
}

// ReportActivities returns every accepted activity selector, including the combined report.
func ReportActivities() []string {
	return append([]string{"all"}, activityNames...)
}

func ReportCommand(options Options) *cli.Command {
	return &cli.Command{
		Name: "report", Usage: "Report organization API usage by project or another supported grouping.",
		HideHelpCommand: true,
		Metadata: map[string]any{
			admin.CredentialsRequiredMetadata: true,
			"completion-root-flag-values":     map[string][]string{"format": {"auto", "text", "json"}},
			"help-content": clihelp.Content{
				Description: "Requires an organization Admin API key and reads every page. Defaults to all usage activities " +
					"for the last 30 complete UTC days, grouped by project. Select one with --activity. " +
					"Terminal project reports look up names when permitted. Redirect for IDs. " +
					"Use --format json or --export csv for machine-readable output.",
				Examples: []clihelp.Example{{Description: "Report the last 30 complete UTC days:", Command: "admin usage report --since 30d --group-by project"}},
			},
		},
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "period", Usage: "Use last-month for the previous UTC calendar month", OnlyOnce: true},
			&cli.StringFlag{Name: "since", Usage: "Relative range of complete UTC days, such as 30d (default)", OnlyOnce: true},
			&cli.StringFlag{Name: "from", Usage: "Inclusive UTC start date (YYYY-MM-DD)", OnlyOnce: true},
			&cli.StringFlag{Name: "to", Usage: "Exclusive UTC end date (YYYY-MM-DD)", OnlyOnce: true},
			&cli.StringFlag{Name: "group-by", Usage: "Group by project, user, api-key, or model, where supported", Value: "project", OnlyOnce: true},
			&cli.StringFlag{Name: "activity", Usage: "Usage activity: " + strings.Join(ReportActivities(), ", "), Value: "all", OnlyOnce: true},
			&cli.StringFlag{Name: "export", Usage: "Write CSV to stdout: csv; use without --format", OnlyOnce: true},
		},
		Action: func(ctx context.Context, command *cli.Command) error { return handleReport(ctx, command, options) },
	}
}

type report struct {
	From         string           `json:"from"`
	To           string           `json:"to"`
	Timezone     string           `json:"timezone"`
	StartTime    int64            `json:"start_time"`
	EndTime      int64            `json:"end_time"`
	GroupBy      string           `json:"group_by"`
	Partial      bool             `json:"partial"`
	Activities   []activityReport `json:"activities"`
	projectNames map[string]string
}

type activityReport struct {
	Activity string               `json:"activity"`
	Status   string               `json:"status"`
	Reason   string               `json:"reason,omitempty"`
	Rows     []transform.UsageRow `json:"rows"`
}

func handleReport(parent context.Context, command *cli.Command, policies Options) error {
	root := command.Root()
	if command.Args().Present() {
		return &commands.LocalError{Message: "usage reports take no positional arguments"}
	}
	format, err := reportFormat(command)
	if err != nil {
		return err
	}
	activityName := command.String("activity")
	activity, ok := activities[activityName]
	if !ok && activityName != "all" {
		return &commands.LocalError{Message: "choose --activity from all, " + strings.Join(activityNames, ", ")}
	}
	group := command.String("group-by")
	dimension, ok := apiGroupings[group]
	if !ok {
		return &commands.LocalError{Message: "usage reports support --group-by project, user, api-key, or model"}
	}
	if activityName != "all" && !activity.supportsGroup(group) {
		return &commands.LocalError{Message: fmt.Sprintf("%s usage supports --group-by %s", activityName, strings.ReplaceAll(activity.groupings, " ", ", "))}
	}
	from, to, err := reportDates(command)
	if err != nil {
		return err
	}
	start, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return &commands.LocalError{Message: "--from requires a YYYY-MM-DD UTC date", Cause: err}
	}
	end, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return &commands.LocalError{Message: "--to requires a YYYY-MM-DD UTC date", Cause: err}
	}
	if start.Unix() <= 0 || !start.Before(end) {
		return &commands.LocalError{Message: "choose dates after the Unix epoch with --to later than --from"}
	}
	options, err := policies.PrepareRequest(command)
	if err != nil {
		return err
	}
	result := report{
		From: from, To: to, Timezone: "UTC", StartTime: start.Unix(), EndTime: end.Unix(),
		GroupBy: group,
	}
	client := openai.NewClient(policies.DefaultRequestOptions(command)...)
	names := activityNames
	if activityName != "all" {
		names = []string{activityName}
	}
	err = withReportInterrupts(parent, func(ctx context.Context) error {
		if err := collectActivities(ctx, client, options, names, dimension, command.Bool("debug"), &result); err != nil {
			return err
		}
		secrets := request.ConfiguredCredentials(root, os.LookupEnv)
		var ids map[string]bool
		if format == "text" && dimension == "project_id" && terminal.IsWriterTerminal(root.Writer) {
			ids = make(map[string]bool)
		}
		for _, section := range result.Activities {
			for _, row := range section.Rows {
				if err := ctx.Err(); err != nil {
					return err
				}
				id := valueOr(row.GroupID, "")
				if request.ReflectsCredential(id, secrets) {
					return &commands.LocalError{Message: "The Usage API returned an invalid report label. The CLI wrote no report. " +
						"Check any --base-url or OPENAI_BASE_URL override before retrying."}
				}
				if ids != nil && id != "" {
					ids[id] = true
				}
			}
		}
		if len(ids) > 0 {
			result.projectNames = admin.ReportProjectNames(ctx, command, client.Admin.Organization.Projects, options, ids)
		}
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	if err := writeReport(parent, root.Writer, format, dimension, result); err != nil {
		return &commands.LocalError{Message: "Could not write the usage report. Check the output file or pipe.", Cause: err}
	}
	if err := parent.Err(); err != nil {
		return err
	}
	for _, summary := range result.Activities {
		if summary.Status != "unavailable" {
			return nil
		}
	}
	return &commands.LocalError{Message: "No usage activities were available. Check the selected organization, Admin key permissions, and grouping."}
}

func reportDates(command *cli.Command) (string, string, error) {
	from, to, err := reporting.ResolveDates(command, "30d")
	if err != nil {
		return "", "", &commands.LocalError{Message: err.Error(), Cause: err}
	}
	return from, to, nil
}

func withReportInterrupts(parent context.Context, collect func(context.Context) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for range interrupts {
			cancel()
		}
	}()
	stop := sync.OnceFunc(func() {
		signal.Stop(interrupts)
		close(interrupts)
		<-drained
	})
	defer stop()
	err := collect(ctx)
	// Drain delivered interrupts and restore normal handling before writing to stdout.
	stop()
	if err == nil {
		err = ctx.Err()
	}
	interrupted := ctx.Err() != nil && parent.Err() == nil
	if interrupted && errors.Is(err, context.Canceled) {
		return &reportInterrupt{err}
	}
	return err
}

type reportInterrupt struct{ error }

func (e *reportInterrupt) Unwrap() error { return e.error }
func (e *reportInterrupt) ExitCode() int { return 130 }

func reportFormat(command *cli.Command) (string, error) {
	root := command.Root()
	format := strings.ToLower(root.String("format"))
	if root.IsSet("transform") || root.IsSet("raw-output") {
		return "", &commands.LocalError{Message: "usage reports do not support --transform or --raw-output; use --format json"}
	}
	if command.IsSet("export") {
		if command.String("export") != "csv" || root.IsSet("format") {
			return "", &commands.LocalError{Message: "use --export csv without --format"}
		}
		return "csv", nil
	}
	switch format {
	case "", "auto", "text":
		return "text", nil
	case "json":
		return format, nil
	}
	return "", &commands.LocalError{Message: "usage reports support --format auto, text, or json; use --export csv for CSV"}
}

// Bound parallelism across activities. Each activity still follows its own
// cursors serially and the SDK retains its retry and rate-limit policy.
const maxConcurrentActivities = 3

func collectActivities(parent context.Context, client openai.Client, options []option.RequestOption, names []string, dimension string, debug bool, result *report) error {
	summaries := make([]activityReport, len(names))
	pending := make(chan int, len(names))
	for i, name := range names {
		summaries[i] = activityReport{Activity: name, Status: "complete", Rows: []transform.UsageRow{}}
		if !activities[name].supportsGroup(result.GroupBy) {
			summaries[i].Status, summaries[i].Reason = "unavailable", "grouping_not_supported"
			continue
		}
		pending <- i
	}
	close(pending)

	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	// Each index has a single owner. Never write output or combine partial
	// statuses until all workers have stopped.
	collect := func(i int) {
		summary := &summaries[i]
		name := summary.Activity
		rows, partial, err := readUsage(ctx, client, options, activities[name], dimension, result.StartTime, result.EndTime)
		if err != nil {
			reason := activityUnavailable(err)
			if len(names) == 1 || reason == "" {
				cancel(reportReadFailure(name+" usage", err))
				return
			}
			summary.Status, summary.Reason = "unavailable", reason
			return
		}
		summary.Rows = rows
		switch {
		case partial:
			summary.Status = "partial"
		case len(rows) == 0:
			summary.Status = "no_records"
		}
	}

	// A missing or inaccessible activity does not confirm that the key
	// works. Keep probing serially until a read succeeds or a fatal error
	// cancels the report, so a rejected key causes only one failed attempt.
	for i := range pending {
		collect(i)
		if ctx.Err() != nil || summaries[i].Status != "unavailable" {
			break
		}
	}
	drain := func() {
		for i := range pending {
			if ctx.Err() != nil {
				return
			}
			collect(i)
		}
	}
	if debug || len(pending) < 2 {
		// Keep request and response diagnostics together in debug output.
		drain()
	} else {
		var workers sync.WaitGroup
		for range min(maxConcurrentActivities, len(pending)) {
			workers.Go(drain)
		}
		workers.Wait()
	}
	// A caller can attach a private cause to its context. Only propagate
	// the standard cancellation error in that case.
	if err := parent.Err(); err != nil {
		return err
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	for _, summary := range summaries {
		result.Partial = result.Partial || summary.Status == "partial" || summary.Status == "unavailable"
	}
	result.Activities = summaries
	return nil
}

func activityUnavailable(err error) string {
	var apiError *openai.Error
	if errors.As(err, &apiError) {
		switch apiError.StatusCode {
		case http.StatusForbidden:
			return "access_denied"
		case http.StatusNotFound, http.StatusNotImplemented:
			return "endpoint_unavailable"
		}
	}
	return ""
}

func reportReadFailure(source string, err error) error {
	var apiError *openai.Error
	if !errors.As(err, &apiError) {
		return err
	}
	message := fmt.Sprintf("Could not read %s (HTTP %d). No report was written.", source, apiError.StatusCode)
	switch apiError.StatusCode {
	case http.StatusUnauthorized:
		message += " Check the Admin API key and any explicit Authorization header."
	case http.StatusForbidden:
		message += " Check the selected organization and the Admin API key's Usage API permissions."
	}
	return &commands.LocalError{Message: message}
}

func readUsage(ctx context.Context, client openai.Client, options []option.RequestOption, activity usageActivity, dimension string, start, end int64) ([]transform.UsageRow, bool, error) {
	request := append([]option.RequestOption{}, options...)
	request = append(request,
		option.WithQuery("start_time", strconv.FormatInt(start, 10)),
		option.WithQuery("end_time", strconv.FormatInt(end, 10)),
		option.WithQuery("bucket_width", "1d"),
		option.WithQuery("limit", "31"),
	)
	if dimension != "" {
		request = append(request, option.WithQuery("group_by[]", dimension))
	}
	accumulator := transform.NewUsageAccumulator(activity.object, dimension, activity.metrics, start, end)
	seen := map[string]bool{}
	cursor := ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var raw []byte
		var response *http.Response
		pageOptions := append([]option.RequestOption{}, request...)
		pageOptions = append(pageOptions, option.WithResponseBodyInto(&raw), option.WithResponseInto(&response))
		if cursor != "" {
			pageOptions = append(pageOptions, option.WithQuery("page", cursor))
		}
		if err := activity.request(&client.Admin.Organization.Usage, ctx, pageOptions...); err != nil {
			return nil, false, err
		}
		if err := reporting.CheckPageStatus("Usage", response); err != nil {
			return nil, false, err
		}
		more, next, err := accumulator.AddPage(ctx, raw)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			if errors.Is(err, transform.ErrRepeatedReportBucket) {
				return nil, false, &commands.LocalError{Message: "The Usage API repeated a bucket. To avoid double counting, no report was written.", Cause: err}
			}
			return nil, false, &commands.LocalError{Message: "The Usage API returned invalid report data. No report was written.", Cause: err}
		}
		if !more {
			return accumulator.Rows(ctx)
		}
		if next == "" || seen[next] {
			return nil, false, &commands.LocalError{Message: "Usage report pagination stalled: missing or repeated next_page. No report was written."}
		}
		seen[next] = true
		cursor = next
	}
}

func writeReport(ctx context.Context, destination io.Writer, format, dimension string, result report) error {
	out := output.Writer{Context: ctx, Sink: destination}
	switch format {
	case "json":
		return json.NewEncoder(out).Encode(result)
	case "csv":
		return writeCSV(ctx, out, terminal.IsWriterTerminal(destination), dimension, result.Activities)
	}
	tty := terminal.IsWriterTerminal(destination)
	period := result.From + " to " + result.To + " UTC (end exclusive)"
	if tty {
		period = reporting.DateRange(result.StartTime, result.EndTime, "UTC")
	}
	if _, err := fmt.Fprintln(out, "Period:", period); err != nil {
		return err
	}
	if result.Partial {
		if _, err := io.WriteString(out, "Partial report: some activities or measures are unavailable.\n"); err != nil {
			return err
		}
	}
	for _, summary := range result.Activities {
		if err := writeActivity(ctx, out, dimension, summary, tty, result.projectNames); err != nil {
			return err
		}
	}
	return nil
}

func writeActivity(ctx context.Context, out io.Writer, dimension string, summary activityReport, tty bool, projectNames map[string]string) error {
	if _, err := fmt.Fprintf(out, "\nUsage: %s\n", summary.Activity); err != nil {
		return err
	}
	if summary.Status == "unavailable" {
		_, err := fmt.Fprintf(out, "Unavailable (%s).\n", strings.ReplaceAll(summary.Reason, "_", " "))
		return err
	}
	if len(summary.Rows) == 0 {
		_, err := io.WriteString(out, "No usage records.\n")
		return err
	}
	activity := activities[summary.Activity]
	table := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if tty && dimension == "project_id" {
		dimension = "project"
	}
	header := []string{strings.ToUpper(strings.ReplaceAll(dimension, "_", " "))}
	for _, metric := range activity.metrics {
		header = append(header, strings.ToUpper(strings.ReplaceAll(metric.Name, "_", " ")))
	}
	if _, err := fmt.Fprintln(table, strings.Join(header, "\t")); err != nil {
		return err
	}
	writeRow := func(group string, counts map[string]*string) error {
		record := []string{group}
		for _, metric := range activity.metrics {
			value := counts[metric.Name]
			if tty && value != nil {
				record = append(record, reporting.Digits(*value))
			} else {
				record = append(record, valueOr(value, "unknown"))
			}
		}
		_, err := fmt.Fprintln(table, strings.Join(record, "\t"))
		return err
	}
	for _, row := range summary.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		group := "(unattributed)"
		if row.GroupID != nil {
			group = *row.GroupID
			if name := projectNames[group]; name != "" {
				group = name
			}
			if tty {
				group = reporting.GroupLabel(group)
			}
			group = safeCell(group)
			if group == "" {
				group = "(empty ID)"
			}
		}
		if err := writeRow(group, row.Metrics); err != nil {
			return err
		}
	}
	if tty {
		totals, err := transform.UsageTotals(ctx, summary.Rows, activity.metrics)
		if err != nil {
			return err
		}
		if totals != nil {
			if err := writeRow("Total", totals); err != nil {
				return err
			}
		}
	}
	return table.Flush()
}

func writeCSV(ctx context.Context, out io.Writer, tty bool, dimension string, summaries []activityReport) error {
	writer := csv.NewWriter(out)
	header := []string{"activity", dimension, "measure", "value", "status", "reason"}
	if err := writer.Write(header); err != nil {
		return err
	}
	for _, summary := range summaries {
		if err := writeActivityCSV(ctx, writer, tty, summary); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func writeActivityCSV(ctx context.Context, writer *csv.Writer, tty bool, summary activityReport) error {
	if len(summary.Rows) == 0 {
		return writer.Write([]string{summary.Activity, "", "", "", summary.Status, summary.Reason})
	}
	activity := activities[summary.Activity]
	for _, row := range summary.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		group := reporting.CSVText(valueOr(row.GroupID, ""))
		if tty {
			group = safeCell(group)
		}
		for _, metric := range activity.metrics {
			value := valueOr(row.Metrics[metric.Name], "")
			if err := writer.Write([]string{summary.Activity, group, metric.Name, value, summary.Status, summary.Reason}); err != nil {
				return err
			}
		}
	}
	return nil
}

func valueOr(value *string, fallback string) string {
	if value == nil {
		return fallback
	}
	return *value
}

func safeCell(value string) string {
	return readable.Text(jsonview.SanitizeTerminalString(value))
}
