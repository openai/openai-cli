package images

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/commandsuggest"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-cli/internal/terminalimage"
	"github.com/openai/openai-go/v4"
	"github.com/urfave/cli/v3"
)

// Only the prompt already displayed by the picker may enter loading feedback.
type imagePickerLoadingPromptKey struct{}

// Only a bare interactive command enters the picker. Explicit flags and piped
// bodies retain their existing validation, defaults and output behavior.
func imagePickerWorkflow(next cli.ActionFunc, opts SavingOptions) cli.ActionFunc {
	return func(ctx context.Context, command *cli.Command) (resultErr error) {
		out, ok := command.Root().Writer.(*os.File)
		if !ok || out != os.Stdout || !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(out.Fd()) ||
			strings.EqualFold(os.Getenv("TERM"), "dumb") || !imagePickerRequested(command) {
			return next(ctx, command)
		}
		scope, _ := imageHistoryFor(command)
		lookupCtx, cancelLookup := context.WithCancel(ctx)
		defer cancelLookup()
		var accountModels func() tea.Cmd
		if opts.RequestOptions != nil && opts.DefaultRequestOptions != nil {
			accountModels = func() tea.Cmd { return prepareStudioModelLookup(lookupCtx, command.Root(), opts) }
		}
		// Keep the executable binding through initial input and every request.
		// The picker reuses this binding across native frames and their cleanup.
		var closeOutput func() error
		konsole := interactiveImageEligible(true, true, os.Getenv, runtime.GOOS)
		iterm := imagePickerUsesITerm(os.Getenv)
		if konsole || iterm || os.Getenv("TMUX") != "" && os.Getenv("TMUX_PANE") != "" {
			// Bind before any nested writer so group signals leave a helper
			// available to restore the temporary screen and terminal modes.
			ctx, closeOutput = terminalimage.PrepareInteractiveImageOutput(ctx, out)
		} else {
			ctx, closeOutput = prepareNativeImageOutput(ctx, command)
		}
		var reporter *cliterminal.Output
		defer func() {
			resultErr = errors.Join(resultErr, closeOutput())
			if reporter != nil {
				resultErr = reportInteractiveImageFailure(ctx, command, reporter, imagePickerReportFailure(resultErr), PreviewOptions{ShowError: opts.ShowError})
			}
		}()
		if opts.DiagnosticsAllowed(ctx) && !command.Root().Bool("debug") && opts.ErrorFormat(command.Root()) == "text" && command.Root().String("transform-error") == "" {
			if (konsole || iterm) && opts.ShowError != nil {
				executable, err := os.Executable()
				if err != nil {
					return err
				}
				// Bind stderr before input. A blocked display can also block the
				// final diagnostic when both descriptors share one terminal.
				reporter, err = cliterminal.NewOutput(cliterminal.DetachedOutputContext(ctx), executable, os.Stderr)
				if err != nil {
					return err
				}
				ctx = context.WithValue(ctx, imagePickerDiagnosticOutputKey{}, reporter)
			}
			workspaceCtx, closeWorkspaceOutput := terminalimage.PrepareNativeImageOutput(ctx, out)
			defer func() { resultErr = errors.Join(resultErr, closeWorkspaceOutput()) }()
			workspace := &imagePickerWorkspace{out: out, root: command.Root(), context: workspaceCtx, iterm: iterm}
			defer func() { resultErr = errors.Join(resultErr, workspace.close()) }()
			var connection imagePickerConnection
			if request.HasProfileSelection(command.Root()) {
				connection.args, connection.private = request.NextCommandOptions(command.Root())
			}
			result, err := runImagePickerSession(workspaceCtx, os.Stdin, out, imagePickerOptions{connection: connection, editScope: scope.scope, accountModels: accountModels, workspace: workspace, printCommand: func(text string) error {
				return commandsuggest.WriteLine(command, out, text)
			}, generate: func(requestCtx context.Context, result *imagePickerResult) error {
				return runImagePickerAction(requestCtx, command, result.Args, next)
			}})
			if err != nil {
				return err
			}
			if result.Canceled {
				code := result.ExitCode
				if code == 0 {
					code = 130
				}
				return cli.Exit("", code)
			}
			return nil
		}
		return runImagePickerDrafts(ctx, command, next, os.Stderr, func(options imagePickerOptions) (imagePickerResult, error) {
			options.editScope = scope.scope
			options.accountModels = accountModels
			return runImagePickerSession(ctx, os.Stdin, out, options)
		})
	}
}

// Sessions can restore a local draft. Each request still requires an explicit
// selection from the picker; restoring text never starts generation.
func runImagePickerDrafts(ctx context.Context, command *cli.Command, next cli.ActionFunc, diagnostics io.Writer, pick func(imagePickerOptions) (imagePickerResult, error)) error {
	printCommand := func(text string) error { return commandsuggest.WriteLine(command, command.Root().Writer, text) }
	options := imagePickerOptions{printCommand: printCommand}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result, err := pick(options)
		if err != nil {
			return err
		}
		if result.Canceled {
			code := result.ExitCode
			if code == 0 {
				code = 130
			}
			return cli.Exit("", code)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if result.PrintOnly {
			return nil
		}
		options = imagePickerOptions{printCommand: printCommand, Prompt: result.settings.prompt, initial: &result.settings, resuming: true}
		requestCtx := context.WithValue(ctx, imagePickerLoadingPromptKey{}, result.settings.prompt)
		requestErr := runImagePickerAction(requestCtx, command, result.Args, next)
		if err := requestErr; err != nil {
			if ctx.Err() != nil || !imagePickerRecoverableRequest(err) {
				return err
			}
			// ErrWriter can be an unflushed usage buffer. Show the failure on
			// real stderr before returning input ownership to the picker.
			if displayErr := writeImagePickerRequestMessage(ctx, diagnostics, err, result.draftSaved); displayErr != nil {
				return errors.Join(err, displayErr)
			}
			options.initialTone = imageSecondary
			options.initialNote = "Your prompt and settings are still here. Press Enter to try again."
			if imagePickerCredentialFailure(err) {
				options.initialTone = imageWarning
				options.initialNote = "Draft not saved. Copy before Ctrl+C."
				if result.draftSaved {
					options.initialTone = imageSuccess
					options.initialNote = "Draft saved."
				}
			}
		} else {
			options.initialTone = imageSuccess
			options.initialNote = "All images saved. Edit your prompt or settings to create more."
		}
	}
}

func imagePickerCredentialFailure(err error) bool {
	var apiError *openai.Error
	return errors.As(err, &apiError) && (apiError.StatusCode == http.StatusUnauthorized || apiError.StatusCode == http.StatusForbidden)
}

// Escape all text before adding local heading emphasis. Redirected diagnostics
// and terminals that opt out of styling retain the same readable plain layout.
func writeImagePickerRequestMessage(ctx context.Context, out io.Writer, failure error, draftSaved bool) error {
	diagnostic := imagePickerRequestDiagnostic(failure, draftSaved)
	heading := readable.Text(diagnostic.heading)
	if cliterminal.IsWriterTerminal(out) && os.Getenv("NO_COLOR") == "" && os.Getenv("FORCE_COLOR") != "0" && os.Getenv("TERM") != "dumb" {
		heading = lipgloss.NewStyle().Bold(true).Render(heading)
	}
	var body strings.Builder
	body.WriteString(heading)
	for _, detail := range diagnostic.details {
		body.WriteByte('\n')
		body.WriteString(readable.Text(detail.text))
	}
	message := strings.TrimRight(body.String(), "\n") + "\n\n"
	_, err := io.WriteString(clioutput.Writer{Context: ctx, Sink: out}, message)
	return err
}

type imagePickerDetail struct {
	text string
	tone imagePickerTone
}

// Keep the heading and semantic details together until an output boundary.
// A heading-free diagnostic carries workspace warnings without a request failure.
type imagePickerDiagnostic struct {
	heading string
	details []imagePickerDetail
}

// The picker needs a next step, not API troubleshooting output. These local
// messages never include server prose, credentials, request values, or server URLs.
// Flag-based and structured commands keep the shared error presenter.
func imagePickerRequestDiagnostic(err error, draftSaved bool) imagePickerDiagnostic {
	message := func(heading, action string) imagePickerDiagnostic {
		return imagePickerDiagnostic{heading: heading, details: []imagePickerDetail{{text: action, tone: imageSecondary}}}
	}
	var apiError *openai.Error
	if errors.As(err, &apiError) {
		if imagePickerCredentialFailure(err) {
			heading, action := "Authentication failed", "Check your API key and API settings, then reopen Images in this terminal."
			if apiError.StatusCode == http.StatusForbidden {
				heading, action = "Access denied", "Check your project permissions or use a key with access."
			}
			diagnostic := message(heading, action)
			draft := imagePickerDetail{text: "Draft not saved. Copy your prompt before exiting.", tone: imageWarning}
			if draftSaved {
				draft = imagePickerDetail{text: "Your submitted draft is saved.", tone: imageSecondary}
			}
			diagnostic.details = append(diagnostic.details, draft)
			return diagnostic
		}
		switch apiError.StatusCode {
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			switch apiError.Code {
			case "content_policy_violation":
				return message("This prompt wasn't accepted by the image safety checks.", "Try a different description.")
			case "model_not_found":
				return message("This model isn't available for your project.", "Try another model.")
			}
			return message("Couldn't create your image.", "Try changing the prompt or settings.")
		case http.StatusNotFound:
			return message("The model or image service wasn't found.", "Try another model or check your API address.")
		case http.StatusTooManyRequests:
			switch apiError.Code {
			case "insufficient_quota", "billing_hard_limit_reached", "credit_balance_exhausted", "organization_spend_limit_exceeded", "project_spend_limit_exceeded", "organization_usage_limit_exceeded":
				return message("Your project has reached its API usage or billing limit.", "Check your billing and limits before trying again.")
			}
			return message("Too many requests right now.", "Wait a moment before trying again.")
		case http.StatusRequestTimeout, http.StatusGatewayTimeout:
			return message("The image request timed out.", "Check API usage before trying again.")
		}
		return message("The image service couldn't finish this request.", "Check API usage before trying again.")
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return message("The image request timed out.", "Check API usage before trying again.")
	}
	return message("The connection to the image service failed.", "Check your connection and API usage before trying again.")
}

// Only request failures can reopen a draft. Saving/preview failures may follow
// paid work or partial output; terminal failures and cancellation must exit.
// Every member of a joined failure must be recoverable.
func imagePickerRecoverableRequest(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	switch failure := err.(type) {
	case cli.ExitCoder, *SavingError, *clioutput.WriteError:
		return false
	case interface{ Unwrap() []error }:
		causes := failure.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !imagePickerRecoverableRequest(cause) {
				return false
			}
		}
		return true
	case *openai.Error, *url.Error, net.Error:
		return true
	case interface{ Unwrap() error }:
		return imagePickerRecoverableRequest(failure.Unwrap())
	default:
		return false
	}
}

func runImagePickerAction(ctx context.Context, command *cli.Command, args []string, next cli.ActionFunc) error {
	if len(args) >= 2 && args[1] == "edit" {
		group := command.Root().Command("images")
		if group == nil || group.Command("edit") == nil {
			return errors.New("the image edit command is unavailable")
		}
		edit := group.Command("edit")
		// Keep the parsed invocation's root, inherited options and empty arguments.
		// The sibling supplies the registered edit action and its field declarations.
		invocation := *command
		invocation.Name, invocation.Flags = edit.Name, edit.Flags
		invocation.Metadata = make(map[string]any)
		command, next = &invocation, edit.Action
	}
	for i := 2; i < len(args); i += 2 {
		if args[i] == "--image" {
			var paths []string
			for i+1 < len(args) && args[i] == "--image" {
				paths = append(paths, args[i+1])
				i += 2
			}
			i -= 2
			for _, path := range paths {
				if err := verifyImagePickerInput(path, false); err != nil {
					return err
				}
			}
			restore, err := setImagePickerSources(command, paths)
			if err != nil {
				return err
			}
			defer restore()
			continue
		}
		if args[i] == "--markup" {
			if err := verifyImagePickerInput(args[i+1], true); err != nil {
				return err
			}
		}
		restore, err := setImagePickerFlag(command, strings.TrimPrefix(args[i], "--"), args[i+1])
		if err != nil {
			return err
		}
		defer restore()
	}
	// Each request uses the existing saving workflow and generated SDK action.
	// Restore flags before the next draft, including after failed requests.
	return next(ctx, command)
}

// Isolate selections from the shared command tree, including after a failed
// action. A struct copy alone would still share the flag's parsed value.
func setImagePickerSources(command *cli.Command, paths []string) (func(), error) {
	for _, candidate := range command.Flags {
		flag, ok := candidate.(*requestflag.Flag[[]string])
		if !ok || flag.Name != "image" {
			continue
		}
		original, replacement := *flag, *flag
		if err := replacement.PreParse(); err != nil {
			return nil, err
		}
		for _, path := range paths {
			if err := replacement.Set("image", path); err != nil {
				return nil, err
			}
		}
		*flag = replacement
		return func() { *flag = original }, nil
	}
	return nil, errors.New("the image edit command has no local source field")
}

func setImagePickerFlag(command *cli.Command, name, value string) (func(), error) {
	for _, candidate := range command.Flags {
		if !slices.Contains(candidate.Names(), name) {
			continue
		}
		switch flag := candidate.(type) {
		case *requestflag.Flag[string]:
			return setTemporaryImagePickerFlag(flag, name, value)
		case *requestflag.Flag[*string]:
			return setTemporaryImagePickerFlag(flag, name, value)
		case *requestflag.Flag[map[string]any]:
			return setTemporaryImagePickerFlag(flag, name, value)
		case *requestflag.Flag[*int64]:
			return setTemporaryImagePickerFlag(flag, name, value)
		case *cli.StringFlag:
			original, replacement := *flag, *flag
			// Do not mutate an existing parsed value or external destination.
			replacement.Destination = nil
			if err := replacement.PreParse(); err != nil {
				return nil, err
			}
			if err := replacement.Set(name, value); err != nil {
				return nil, err
			}
			*flag = replacement
			return func() { *flag = original }, nil
		}
		break
	}
	return nil, fmt.Errorf("unsupported image picker setting: %s", name)
}

func setTemporaryImagePickerFlag[T string | *string | *int64 | map[string]any](flag *requestflag.Flag[T], name, value string) (func(), error) {
	original, replacement := *flag, *flag
	if err := replacement.PreParse(); err != nil {
		return nil, err
	}
	if err := replacement.Set(name, value); err != nil {
		return nil, err
	}
	*flag = replacement
	return func() { *flag = original }, nil
}

func imagePickerUsesITerm(getenv func(string) string) bool {
	if getenv("TERM_PROGRAM") != "iTerm.app" {
		return false
	}
	if imageTerminalRemote(getenv) {
		return savedImageProtocol("auto", true, getenv) == "iterm"
	}
	// CI can suppress image output. The local iTerm2 window still owns scrolling.
	return getenv("TERM") != "dumb" && !imageTerminalMultiplexed(getenv)
}

func imagePickerRequested(command *cli.Command) bool {
	if command.Args().Len() != 0 {
		return false
	}
	for _, flag := range command.Flags {
		if flag.IsSet() {
			return false
		}
	}
	for _, name := range []string{"format", "format-error", "transform", "transform-error", "raw-output"} {
		if command.Root().IsSet(name) {
			return false
		}
	}
	return true
}
