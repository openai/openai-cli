package batches

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

// WorkflowError contains only local guidance, never API prose or paths.
type WorkflowError struct {
	message    string
	code       int
	cause      error
	submission *submissionRecovery
}

func (e *WorkflowError) Error() string { return e.message }
func (e *WorkflowError) Unwrap() error { return e.cause }
func (e *WorkflowError) ExitCode() int {
	if e.code != 0 {
		return e.code
	}
	return 1
}

func batchError(message string) error { return &WorkflowError{message: message} }

func batchContextError(err error) error {
	quiet := interruptedBatchDiagnostic(err)
	if errors.Is(err, context.Canceled) {
		code := 130
		var signalError *batchSignalError
		if errors.As(err, &signalError) {
			code = signalError.code
		}
		message := "Local batch operation interrupted. The remote batch was not canceled."
		if quiet {
			message = ""
		}
		return &WorkflowError{message: message, code: code, cause: err}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		message := "Local batch wait timed out. The remote batch was not canceled. Retrieve it again to continue waiting."
		if quiet {
			message = ""
		}
		return &WorkflowError{message: message, code: 124, cause: err}
	}
	return err
}

type batchCreateContextKey struct{}

const batchCreateInputKey = "batch-create-input-file-id"

// ObserveCreateInput remembers only the file ID sent by this create command.
// The flag value alone does not include piped JSON or YAML.
func ObserveCreateInput(cmd *cli.Command, body []byte) {
	if _, ok := cmd.Metadata[batchCreateInputKey]; ok {
		cmd.Metadata[batchCreateInputKey] = gjson.GetBytes(body, "input_file_id").Str
	}
}

func (w workflow) configureBatchCommands(root *cli.Command) {
	for _, resource := range root.Commands {
		if resource.Name != "batches" {
			continue
		}
		var submit *cli.Command
		for _, command := range resource.Commands {
			switch command.Name {
			case "list":
				w.configureBatchListWatch(command)
			case "create":
				for _, flag := range command.Flags {
					if endpoint, ok := flag.(*requestflag.Flag[string]); ok && endpoint.Name == "endpoint" {
						endpoint.Usage = batchCreateEndpointUsage()
					}
				}
				submit = w.newBatchSubmitCommand(command)
				previous := command.Action
				command.Action = func(ctx context.Context, cmd *cli.Command) error {
					create := localcommands.CloneResourceCommand(cmd)
					create.Metadata[batchCreateInputKey] = ""
					return previous(context.WithValue(ctx, batchCreateContextKey{}, create), create)
				}
			case "retrieve":
				command.Flags = append(command.Flags,
					&cli.BoolFlag{Name: "wait", Usage: "Wait for a terminal batch status; Ctrl+C stops local waiting only"},
					&cli.DurationFlag{Name: "poll-interval", Value: 10 * time.Second, Usage: "Delay between successful status checks with --wait"},
					&cli.DurationFlag{Name: "wait-timeout", Usage: "Total local wait duration, including requests and retries; 0 waits without a deadline"},
				)
				previous := command.Action
				command.Action = func(ctx context.Context, cmd *cli.Command) error {
					if !cmd.Bool("wait") {
						if cmd.IsSet("poll-interval") || cmd.IsSet("wait-timeout") {
							err := batchError("Use --wait with --poll-interval or --wait-timeout.")
							if !cmd.IsSet("wait") {
								return clihelp.MissingInput(err)
							}
							return err
						}
						return previous(ctx, cmd)
					}
					return w.waitForBatch(ctx, cmd)
				}
			}
		}
		resource.Commands = append(resource.Commands, w.newBatchWaitCommand(), w.newBatchDownloadCommand(), w.newBatchResultsCommand(), w.newBatchInputsCommand(), w.newBatchBrowseCommand())
		if submit != nil {
			resource.Commands = append(resource.Commands, submit)
		}
		return
	}
}

func (w workflow) newBatchWaitCommand() *cli.Command {
	command := &cli.Command{
		Name: "wait", Usage: "Wait for a batch and optionally save its results",
		Description:     "Waits without submitting or canceling remote work. Use --output-dir to save available output.jsonl and error.jsonl without overwriting files.",
		HideHelpCommand: true, Suggest: true,
		Flags: []cli.Flag{
			&requestflag.Flag[string]{
				InputPolicy: requestflag.InputPolicyText, Name: "batch-id", PathParam: "batch_id", Required: true},
			&cli.DurationFlag{Name: "poll-interval", Value: 10 * time.Second, Usage: "Delay between successful status checks"},
			&cli.DurationFlag{Name: "wait-timeout", Usage: "Total local duration, including downloads; 0 waits without a deadline"},
			&cli.StringFlag{Name: "output-dir", TakesFile: true, Usage: "Save available result files in this directory; create it if absent"},
		},
		Action: w.waitForBatch,
	}
	command.Metadata = map[string]any{"help-content": clihelp.Content{
		Description: command.Description,
		Examples:    []clihelp.Example{{Description: "Wait and save available results:", Command: "batches wait --batch-id batch_example --output-dir ./results"}},
	}}
	return command
}

// Parse once, preserving generated positional, @file, and piped input semantics.
func (w workflow) batchRequestOptions(ctx context.Context, cmd *cli.Command) ([]option.RequestOption, error) {
	args := cmd.Args().Slice()
	if !cmd.IsSet("batch-id") && len(args) > 0 {
		if err := cmd.Set("batch-id", args[0]); err != nil {
			return nil, err
		}
		args = args[1:]
	}
	if len(args) > 0 {
		return nil, batchError("Unexpected extra arguments. Use one batch ID.")
	}
	options, err := w.options.RequestOptions(cmd, batchRequestInput{ctx: ctx, file: os.Stdin})
	if ctx.Err() != nil {
		return nil, errors.Join(ctx.Err(), err)
	}
	return options, err
}

func (w workflow) waitForBatch(ctx context.Context, cmd *cli.Command) (err error) {
	interval, timeout := cmd.Duration("poll-interval"), cmd.Duration("wait-timeout")
	if interval <= 0 || timeout < 0 {
		return batchError("--poll-interval must be positive, and --wait-timeout must be zero or positive.")
	}
	ctx, stop := batchSignalContext(ctx)
	defer stop()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	stopReset := context.AfterFunc(ctx, stop)
	defer stopReset()
	defer func() {
		if ctx.Err() != nil {
			err = batchContextError(errors.Join(ctx.Err(), context.Cause(ctx), err))
		}
	}()
	options, err := w.batchRequestOptions(ctx, cmd)
	if err != nil {
		return err
	}
	var destination *batchOutputDirectory
	if cmd.Name == "wait" && cmd.IsSet("output-dir") {
		path := cmd.String("output-dir")
		if path == "" {
			return batchError("Choose a nonempty --output-dir path.")
		}
		// Defer filesystem changes until a matching terminal response is observed.
		destination = &batchOutputDirectory{path: path}
	}
	_, err = w.waitForPreparedBatch(ctx, cmd, options, cmd.String("batch-id"), interval, destination)
	return err
}

type batchWaitState struct {
	Status  string
	Stopped bool
}

// Prepared waits reuse transport options without consuming request input again.
func (w workflow) waitForPreparedBatch(ctx context.Context, cmd *cli.Command, options []option.RequestOption, id string, interval time.Duration, destination *batchOutputDirectory) (state batchWaitState, err error) {
	if w.options.HumanTerminal(ctx, cmd.Root()) {
		err = writeBatchStdout(ctx, os.Stderr, func(progress io.Writer) error {
			return w.pollBatchID(ctx, cmd, options, id, interval, progress, destination, &state)
		})
	} else {
		err = w.pollBatchID(ctx, cmd, options, id, interval, nil, destination, &state)
	}
	return state, err
}

func (w workflow) pollBatch(ctx context.Context, cmd *cli.Command, options []option.RequestOption, interval time.Duration, progress io.Writer, destination *batchOutputDirectory) error {
	return w.pollBatchID(ctx, cmd, options, cmd.String("batch-id"), interval, progress, destination, nil)
}

func (w workflow) pollBatchID(ctx context.Context, cmd *cli.Command, options []option.RequestOption, id string, interval time.Duration, progress io.Writer, destination *batchOutputDirectory, state *batchWaitState) (err error) {
	client := openai.NewClient(w.options.DefaultRequestOptions(cmd)...)
	var previous string
	defer func() {
		// A successful progress write may still be in the helper's pipe when
		// the next poll fails. Allow bounded delivery unless the caller stopped.
		if previous != "" && err != nil && ctx.Err() == nil {
			err = &batchOutputDrainError{err}
		}
	}()
	for {
		var raw []byte
		requestOptions := append(options[:len(options):len(options)], option.WithResponseBodyInto(&raw))
		_, err := client.Batches.Get(ctx, id, requestOptions...)
		if err != nil {
			if ctx.Err() != nil {
				return batchContextError(ctx.Err())
			}
			return err
		}
		valid := gjson.ValidBytes(raw)
		if ctx.Err() != nil {
			return batchContextError(ctx.Err())
		}
		if !valid {
			return batchError("The API returned invalid batch JSON. Local waiting stopped; retrieve the batch again to check its status.")
		}
		batch := gjson.ParseBytes(raw)
		returnedID, validID := batchIDField(batch, "id")
		if !validID || returnedID.Type != gjson.String || returnedID.Str == "" || returnedID.Str != id {
			identity := &batchIdentityError{Requested: id}
			if validID && returnedID.Type == gjson.String {
				identity.Returned = &returnedID.Str
			}
			return &WorkflowError{message: identity.Error(), cause: identity}
		}
		if batchOutcomeRepeated(batch) {
			err := batchError("The API repeated a batch status or request count field. Local waiting stopped. Retrieve the batch again to check its status.")
			return w.ambiguousBatchError(ctx, cmd, batch, "retrieve", err)
		}
		terminal, result := batchWaitResult(batch)
		if terminal && state != nil {
			// Retain the observed status even if progress, downloads, or output fail.
			*state = batchWaitState{Status: batch.Get("status").String(), Stopped: true}
		}
		if progress != nil {
			message := batchProgress(batch)
			if message != previous {
				if err := readable.WriteText(progress, message); err != nil {
					return errors.Join(err, result)
				}
				previous = message
			}
		}
		if terminal {
			var downloadErr error
			if destination != nil {
				if destination.info == nil {
					destination, err = prepareBatchOutputDirectory(ctx, destination.path)
					if err != nil {
						return errors.Join(err, result)
					}
				}
				downloadErr = w.collectBatchFiles(ctx, cmd, client, options, batch, destination)
			}
			outputErr := w.batchShowJSON(ctx, cmd, batch, "retrieve")
			if ctx.Err() != nil {
				return errors.Join(batchContextError(errors.Join(ctx.Err(), outputErr, downloadErr)), result)
			}
			return errors.Join(downloadErr, outputErr, result)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return batchContextError(ctx.Err())
		case <-timer.C:
		}
	}
}

func batchWaitResult(batch gjson.Result) (bool, error) {
	switch batch.Get("status").String() {
	case "validating", "in_progress", "finalizing", "cancelling":
		return false, nil
	case "completed":
		failed, ok := batchCount(batch.Get("request_counts.failed"))
		if ok && failed > 0 {
			return true, batchError("The batch completed with failed requests. Inspect them with batches results --file error.")
		}
		completed, completedOK := batchCount(batch.Get("request_counts.completed"))
		total, totalOK := batchCount(batch.Get("request_counts.total"))
		if !ok || !completedOK || !totalOK || completed != total {
			return true, batchError("The batch completed without consistent request counts. Inspect its response before treating requests as successful.")
		}
		return true, nil
	case "failed":
		return true, batchError("The batch failed. Inspect its errors before creating another batch.")
	case "expired":
		return true, batchError("The batch expired. Inspect available output and error files before deciding what to retry.")
	case "cancelled":
		return true, batchError("The batch was canceled remotely. Inspect available output and error files.")
	default:
		return true, batchError("The API returned an unknown batch status. Inspect the response; local waiting stopped.")
	}
}

func batchCount(value gjson.Result) (uint64, bool) {
	if value.Type != gjson.Number {
		return 0, false
	}
	count, err := strconv.ParseUint(value.Raw, 10, 64)
	return count, err == nil
}

func batchProgress(batch gjson.Result) string {
	status := batch.Get("status").String()
	completed, completedOK := batchCount(batch.Get("request_counts.completed"))
	failed, failedOK := batchCount(batch.Get("request_counts.failed"))
	total, totalOK := batchCount(batch.Get("request_counts.total"))
	validCounts := completedOK && failedOK && totalOK && completed <= total && failed <= total-completed
	if status == "completed" && validCounts && completed+failed == total {
		return fmt.Sprintf("Completed: %d succeeded, %d failed.", completed, failed)
	}
	if status == "in_progress" && validCounts {
		return fmt.Sprintf("Processing: %d of %d requests finished.", completed+failed, total)
	}
	return "Batch status: " + status
}

// Only display a verified batch in formats that preserve every repeated key.
// A summary or path lookup could present one of the values as authoritative.
func (w workflow) ambiguousBatchError(ctx context.Context, cmd *cli.Command, batch gjson.Result, operation string, conflict error) error {
	root := cmd.Root()
	if root.String("transform") != "" {
		return conflict
	}
	switch clioutput.ResolveFormat(clioutput.FormatOptions{Format: root.String("format"), RawOutput: root.Bool("raw-output")}) {
	case "json", "jsonl", "raw":
		outputErr := w.batchShowJSON(ctx, cmd, batch, operation)
		if ctx.Err() != nil {
			return batchContextError(errors.Join(ctx.Err(), context.Cause(ctx), conflict, outputErr))
		}
		if outputErr != nil {
			// Keep both failures in the structured diagnostic without exposing a path.
			return &WorkflowError{
				message: WorkflowErrorMessage(conflict) + "\n" + batchOutputFailureMessage,
				cause:   errors.Join(conflict, outputErr),
			}
		}
	}
	return conflict
}

func (w workflow) batchShowJSON(ctx context.Context, cmd *cli.Command, batch gjson.Result, operation string) error {
	root := cmd.Root()
	var diagnostics io.Writer = terminal.BorrowedWriter{Writer: batchDiagnosticWriter{ctx: ctx, file: os.Stderr}, File: os.Stderr}
	out := root.Writer
	if w.browserOutput != nil {
		out, diagnostics = w.browserOutput, io.Discard
	}
	return writeBatchStdoutWithCleanup(ctx, out, batchOutputCleanupGrace, func(out io.Writer) error {
		return w.options.ShowResult(ctx, cmd, batch, operation, out, diagnostics)
	})
}

// ShowNextCommand renders a safe follow-up hint after batch creation.
func ShowNextCommand(batch gjson.Result, opts HintOptions) error {
	if opts.Route != "(resource) batches > (method) create" || !opts.Response ||
		!opts.Terminal || opts.Transform != "" || opts.RawOutput ||
		opts.Format != "text" {
		return nil
	}
	cmd, ok := opts.Context.Value(batchCreateContextKey{}).(*cli.Command)
	if !ok || !opts.HumanTerminal(opts.Context, cmd.Root()) {
		return nil
	}
	if !gjson.Valid(batch.Raw) || batchOutcomeRepeated(batch) {
		return nil
	}
	id := batchHintID(batch)
	if id == "" {
		return nil
	}
	if input, create := cmd.Metadata[batchCreateInputKey].(string); create && (input == "" || !batchMatchesInput(batch, input)) {
		return nil
	}
	if batchHintNeedsRequestOptions(cmd.Root()) {
		return readable.WriteText(opts.Stderr, "To wait for this batch, reuse the same connection and authentication options with batches retrieve --wait.")
	}
	return readable.WriteText(opts.Stderr, fmt.Sprintf("Follow this batch:\n  %s batches retrieve --batch-id=%s --wait", clihelp.DisplayInvocation(cmd.Root()), id))
}

// Only interpolate an unambiguous token that works in all supported shells.
func batchHintID(batch gjson.Result) string {
	id := batchResponseID(batch)
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return ""
		}
	}
	return id
}

// A new process inherits environment configuration but loses command-line
// overrides. Compare effective values without ever printing private options.
func batchHintNeedsRequestOptions(root *cli.Command) bool {
	selection, _ := requestconfig.ConfiguredProjectContext(root)
	if root.IsSet("header") || root.IsSet("profile") || selection.Profile != "" {
		return true
	}
	// Startup may temporarily normalize an invalid environment URL to this
	// explicit override. The next process would inherit the original value.
	if root.String("base-url") != "" {
		return true
	}
	for _, setting := range []struct{ flag, environment string }{
		{"api-key", "OPENAI_API_KEY"},
		{"admin-api-key", "OPENAI_ADMIN_KEY"},
		{"organization", "OPENAI_ORG_ID"},
		{"project", "OPENAI_PROJECT_ID"},
		{"webhook-secret", "OPENAI_WEBHOOK_SECRET"},
		{requestconfig.MTLSClientCertFileFlag, requestconfig.MTLSClientCertFileEnv},
		{requestconfig.MTLSClientKeyFileFlag, requestconfig.MTLSClientKeyFileEnv},
	} {
		if root.IsSet(setting.flag) && root.String(setting.flag) != os.Getenv(setting.environment) {
			return true
		}
	}
	return false
}

// batchIdentityError retains only response identity, never the batch payload.
type batchIdentityError struct {
	Requested string  `json:"requested_batch_id"`
	Returned  *string `json:"returned_batch_id"`
}

func (*batchIdentityError) Error() string {
	return "The API returned a missing, invalid, or mismatched batch ID. Local waiting stopped; retrieve the requested batch again to check its status."
}

// WaitErrorValue adds response identity to the structured diagnostic without
// interpolating server-controlled IDs into human-readable guidance.
func WaitErrorValue(err error, value gjson.Result) gjson.Result {
	var identity *batchIdentityError
	if !errors.As(err, &identity) {
		return value
	}
	data, _ := json.Marshal(struct {
		Error    json.RawMessage     `json:"error"`
		Identity *batchIdentityError `json:"batch_identity"`
	}{json.RawMessage(value.Raw), identity})
	return gjson.ParseBytes(data)
}
