package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func schemaSelected(root *cli.Command) bool {
	group := root.Command("schema")
	return group != nil && root.Args() != nil && root.Command(root.Args().First()) == group
}

// A closed standard pipe can terminate the process before staging cleanup.
// A full pipe can outlive cancellation. Isolate native writes in the existing
// acknowledged helper. Never change the caller's descriptor flags or deadlines.
func withSchemaWriter(ctx context.Context, sink io.Writer, render func(io.Writer) error) (err error) {
	file, ok := sink.(*os.File)
	if !ok {
		return render(sink)
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 && !isTerminal(file) {
		return render(file)
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	writer, err := newSchemaWriter(ctx, executable, file, terminal.NewOutput)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, writer.worker.Close()) }()
	var out io.Writer = writer
	if isTerminal(file) {
		out = terminal.BorrowedWriter{Writer: out, File: file}
	}
	return render(out)
}

type schemaWriter struct {
	ctx    context.Context
	worker *terminal.Output
}

func newSchemaWriter(
	ctx context.Context, executable string, file *os.File,
	start func(context.Context, string, *os.File) (*terminal.Output, error),
) (schemaWriter, error) {
	// A later write can start a replacement worker using its own context.
	outputCtx := terminal.DetachedOutputContext(ctx)
	worker, err := start(outputCtx, executable, file)
	if err != nil {
		return schemaWriter{}, err
	}
	return schemaWriter{ctx: outputCtx, worker: worker}, nil
}

func (w schemaWriter) Write(data []byte) (int, error) {
	// Bound each write independently so time spent reading the explorer
	// does not consume an output deadline.
	ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
	defer cancel()
	n, err := w.worker.WriteContext(ctx, data)
	if err != nil {
		// The error presenter also writes directly to this sink. Distinguish
		// failed delivery from a renderer that could not produce output.
		return n, &clioutput.WriteError{Err: err}
	}
	return n, nil
}

// Start a secondary writer only if the formatter actually emits a warning.
type schemaWarningWriter struct{ ctx context.Context }

func (w schemaWarningWriter) Write(data []byte) (n int, err error) {
	err = withSchemaWriter(w.ctx, os.Stderr, func(out io.Writer) error {
		var writeErr error
		n, writeErr = out.Write(data)
		return writeErr
	})
	return n, err
}

func writeSchemaNotice(ctx context.Context, message string) error {
	if !outputDiagnosticsAllowed(ctx) {
		return nil
	}
	return readable.WriteText(clioutput.Writer{Context: ctx, Sink: schemaWarningWriter{ctx}}, message)
}

// The schema stays in its file. Only fixed status fields and a byte count
// enter the output pipeline, even with explicit extraction or raw output.
func showSchemaReceipt(ctx context.Context, command *cli.Command, status string, size int) error {
	sink := command.Root().Writer
	if sink == nil {
		sink = os.Stdout
	}
	writeCtx := ctx
	if strings.EqualFold(command.Root().String("format"), "explore") && isTerminal(sink) {
		var stop context.CancelFunc
		writeCtx, stop = schemaExplorerOutputContext(ctx)
		defer stop()
	}
	return withSchemaWriter(writeCtx, sink, func(out io.Writer) error {
		return renderSchemaReceipt(ctx, command, out, status, size)
	})
}

// Cancel the explorer immediately. Bubble Tea can spend 500 ms stopping
// pending input before the renderer restores terminal modes. Allow another
// 500 ms for scheduling and reset writes, shared across the entire shutdown.
func schemaExplorerOutputContext(ctx context.Context) (context.Context, context.CancelFunc) {
	writes, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-writes.Done():
		case <-timer.C:
			cancel()
		}
	})
	return writes, func() {
		cancel()
		if stop() {
			close(done)
		}
		<-done
	}
}

func renderSchemaReceipt(ctx context.Context, command *cli.Command, out io.Writer, status string, size int) error {
	root := command.Root()
	opts := ShowJSONOpts{
		Context: ctx, Stdout: out, Stderr: schemaWarningWriter{ctx}, Title: "schema " + command.Name, CallerHandlesSignals: true,
		Format: root.String("format"), ExplicitFormat: root.IsSet("format"),
		Transform: root.String("transform"), RawOutput: root.Bool("raw-output"),
	}
	if resolvedOutputFormat(opts) == "text" && opts.Transform == "" && !opts.RawOutput {
		message := fmt.Sprintf("Schema %s (%d bytes). Local checks passed. Structured Outputs acceptance remains unchecked.", status, size)
		return readable.WriteText(clioutput.Writer{Context: ctx, Sink: out}, message)
	}
	receipt, err := json.Marshal(map[string]any{
		"status": status, "bytes": size, "local_checks": "passed", "structured_outputs": "unchecked",
	})
	if err != nil {
		return err
	}
	return ShowJSON(gjson.ParseBytes(receipt), opts)
}

// The action has stopped its signal watcher. Give the final diagnostic a
// separate, bounded chance to reach stderr, even when stdout and stderr
// share the same blocked pipe. Never retry directly on the native sink.
func showSchemaFailure(root *cli.Command, failure error) {
	ctx := context.Background()
	if !isTerminal(os.Stderr) || errorOutputFormat(root) != "explore" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	_ = withSchemaWriter(ctx, os.Stderr, func(out io.Writer) error {
		err := showCommandError(ctx, root, failure, out)
		var delivery *clioutput.WriteError
		// The error explorer handles its own SIGINT after the action exits.
		if err == nil || ctx.Err() != nil || errors.As(err, &delivery) || errors.Is(err, tea.ErrInterrupted) ||
			errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		// Keep the standard redacted fallback inside the protected writer.
		return ShowCommandErrorFallback(failure, err, out)
	})
}
