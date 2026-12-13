package decisions

import (
	"context"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

type sendFunc func(context.Context, *cli.Command, []byte) ([]byte, error)

// Repeated paths use the same help and completion as other file inputs.
type pathFlag struct{ cli.StringSliceFlag }

func (*pathFlag) IsFileInput() bool { return true }

// PlaygroundImageFlag returns a fresh flag for each Decisions action.
func PlaygroundImageFlag() cli.Flag {
	return &pathFlag{cli.StringSliceFlag{
		Name:      "playground-image",
		Usage:     "Fill a Playground image placeholder from a local file with --request-file. Repeat in input order, then question order.",
		TakesFile: true,
	}}
}

// EditCommand is separate from create so a pipe can never start a form.
func EditCommand(send sendFunc) *cli.Command {
	return &cli.Command{
		Name:                      "edit",
		Usage:                     "Edit questions, preview images and run a decision in your terminal.",
		Description:               "Start a new request or edit a Playground export in memory. Tab moves between fields. Ctrl+R reviews the request before you send it. Use decisions create for scripts.",
		HideHelpCommand:           true,
		DisableSliceFlagSeparator: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "model", Usage: "Start with the model you select.", OnlyOnce: true},
			&pathFlag{cli.StringSliceFlag{Name: "request-file", Usage: "Open one or more local JSON or YAML files in separate drafts. Repeat to switch between requests.", TakesFile: true}},
			&pathFlag{cli.StringSliceFlag{Name: "image", Usage: "Attach a PNG, JPEG or WebP to the input. Repeat for more images.", TakesFile: true}},
			PlaygroundImageFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Present() {
				return problem("Use --image PATH or --request-file PATH with decisions edit.")
			}
			root := cmd.Root()
			for _, name := range []string{"format", "transform", "raw-output", "quiet", "debug", "debug-body", "debug-sse", "verbose"} {
				if root.IsSet(name) {
					if name == "format" && (strings.EqualFold(root.String(name), "auto") || strings.EqualFold(root.String(name), "text")) {
						continue
					}
					return problem("Use decisions create for output formats, extraction, quiet mode or diagnostics.")
				}
			}
			in, _ := root.Reader.(*os.File)
			out, _ := root.Writer.(*os.File)
			if in == nil || out == nil || !term.IsTerminal(in.Fd()) || !term.IsTerminal(out.Fd()) || strings.EqualFold(os.Getenv("TERM"), "dumb") {
				return problem("The Decisions editor needs terminal input and output. Use decisions create for scripts.")
			}
			pages, err := openRequests(ctx, cmd)
			if err != nil {
				return err
			}
			return runEditor(ctx, in, out, pages, func(ctx context.Context, body []byte) ([]byte, error) { return send(ctx, cmd, body) })
		},
	}
}

func openRequests(ctx context.Context, cmd *cli.Command) ([]requestPage, error) {
	files := cmd.StringSlice("request-file")
	if len(files) > 1 && cmd.IsSet("image") {
		return nil, problem("Use --image with a single draft. For multiple drafts, attach input images in the editor.")
	}
	pages := make([]requestPage, max(1, len(files)))
	shell := terminal.ParentShell(ctx)
	if shell == "" {
		shell = "bash"
	}
	invocation := clihelp.RecoveryInvocation(cmd.Root(), shell)
	for i := range pages {
		d := draft{questions: []question{newQuestion()}}
		if len(files) != 0 {
			var err error
			d, err = loadDraft(ctx, files[i])
			if err != nil {
				return nil, err
			}
		}
		d.shell, d.invocation = shell, invocation
		if cmd.IsSet("model") {
			d.model, d.changed = cmd.String("model"), true
		}
		if d.model != "" {
			pages[i].focus = 1
		}
		pages[i].d = d
	}
	if err := attachPaths(ctx, pages, cmd.StringSlice("playground-image")); err != nil {
		return nil, err
	}
	for _, path := range cmd.StringSlice("image") {
		var a attachment
		if err := a.attach(ctx, path); err != nil {
			return nil, err
		}
		d := &pages[0].d
		d.input.photos = append(d.input.photos, a)
		d.changed = true
	}
	return pages, nil
}

type submit func(context.Context, []byte) ([]byte, error)

// Bubble Tea can queue several keys from one terminal read while the editor
// draws a large prompt. Remember what had reached the terminal at read time.
type editorInput struct {
	*os.File
	written *atomic.Uint64
	seen    atomic.Uint64
}

func (in *editorInput) Read(b []byte) (int, error) {
	n, err := in.File.Read(b)
	if n > 0 {
		in.seen.Store(in.written.Load())
	}
	return n, err
}

// Bubble Tea owns the terminal until Run returns. Stop on a failed frame so
// unseen keyboard input cannot authorize a request.
type checkedOutput struct {
	output.TerminalWriter
	stop   context.CancelFunc
	once   sync.Once
	frames atomic.Uint64
	err    error
}

func (w *checkedOutput) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	if err != nil {
		w.once.Do(func() { w.err = err; w.stop() })
	} else if n > 0 {
		w.frames.Add(1)
	}
	return n, err
}
func (w *checkedOutput) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func runEditor(parent context.Context, in, out *os.File, pages []requestPage, send submit) error {
	width, height, err := term.GetSize(out.Fd())
	if err != nil {
		return problem("Cannot read the terminal size. Use decisions create for scripts.")
	}
	signals, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithCancel(signals)
	defer cancel()
	profile := terminal.ColorProfile(out, os.Environ(), true)
	m := &editor{
		ctx: ctx, out: out, send: send, pages: pages, requestPage: &pages[0],
		width: width, height: height, color: profile >= colorprofile.ANSI,
		dark: terminal.DarkBackground(os.Getenv("COLORFGBG")),
	}
	w := &checkedOutput{TerminalWriter: output.TerminalWriter{Writer: output.Writer{Context: context.Background(), Sink: out}, File: out}, stop: cancel}
	reader := &editorInput{File: in, written: &w.frames}
	m.frames, m.inputFrame = &w.frames, &reader.seen
	if runtime.GOOS == "windows" {
		// The Windows console adapter reads events directly from the handle.
		m.inputFrame = m.frames
	}
	p := tea.NewProgram(m, tea.WithInput(reader), tea.WithOutput(w), tea.WithContext(ctx), tea.WithoutSignalHandler(), tea.WithWindowSize(width, height), tea.WithColorProfile(profile))
	_, runErr := p.Run()
	cancel()
	m.workers.Wait()
	if w.err != nil {
		return &commands.LocalError{Message: "Could not write the Decisions editor. Check terminal output.", Cause: w.err}
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	if signals.Err() != nil {
		return cli.Exit("", 130)
	}
	if runErr != nil {
		return &commands.LocalError{Message: "Could not run the Decisions editor. Check your terminal.", Cause: runErr}
	}
	return m.failure
}
