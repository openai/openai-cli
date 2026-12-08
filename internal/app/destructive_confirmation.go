package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"

	"github.com/muesli/cancelreader"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/audio"
	"github.com/openai/openai-go/v4/option"

	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

type destructiveActionKey struct{}

type destructiveInvocation struct {
	target destructiveTarget
	status int
	empty  bool
}

var errDeclined = errors.New("destructive action declined")

func interactiveDestruction(cmd *cli.Command) bool {
	return commandTerminals(cmd.Root()) && !terminal.InCI(os.Getenv)
}

func configureDestructiveActions(command *cli.Command) {
	localHistory := command.Name == "history" && command.Metadata[audio.LocalMetadata] == true
	if command.Action != nil && (isDestructiveCommand(command) || localHistory) {
		action := command.Action
		command.Action = func(ctx context.Context, cmd *cli.Command) error {
			if !interactiveDestruction(cmd) || localHistory && (!cmd.Bool("clear") || cmd.Args().Present()) {
				return action(ctx, cmd)
			}
			state := &destructiveInvocation{}
			ctx = context.WithValue(ctx, destructiveActionKey{}, state)
			if localHistory {
				state.target = destructiveTarget{Verb: "Clear", Past: "Cleared", Target: "local audio history"}
				if err := confirmTarget(ctx, cmd, state.target); err != nil {
					return finishDestructiveAction(err)
				}
			}
			if err := action(ctx, cmd); err != nil {
				return finishDestructiveAction(err)
			}
			// Void SDK operations have no ShowJSON call. A 202 only accepts the request.
			opts := ShowJSONOpts{Context: ctx, Format: cmd.Root().String("format"), RawOutput: cmd.Root().Bool("raw-output"), Transform: cmd.Root().String("transform"), Stdout: cmd.Root().Writer}
			if state.target.Void && destructiveText(opts) {
				return state.writeResult(gjson.Result{}, opts)
			}
			return nil
		}
	}
	for _, child := range command.Commands {
		configureDestructiveActions(child)
	}
}

func finishDestructiveAction(err error) error {
	if errors.Is(err, errDeclined) {
		_, writeErr := fmt.Fprintln(os.Stderr, "Canceled. Nothing was deleted.")
		return writeErr
	}
	return err
}

func confirmDestructiveRequest(cmd *cli.Command) option.Middleware {
	return func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		target, err := lookupDestructiveTarget(cmd, req)
		if err != nil {
			return nil, err
		}
		if target.Verb == "" {
			return next(req)
		}
		state, _ := req.Context().Value(destructiveActionKey{}).(*destructiveInvocation)
		if state == nil || state.target.Verb != "" {
			return nil, errors.New("the destructive request has no unused terminal confirmation")
		}
		if err := confirmTarget(req.Context(), cmd, target); err != nil {
			return nil, err
		}
		state.target = target
		response, err := next(req)
		if response != nil {
			state.status = response.StatusCode
			state.empty = response.ContentLength == 0 || response.Body == http.NoBody
		}
		return response, err
	}
}

func confirmTarget(ctx context.Context, cmd *cli.Command, target destructiveTarget) (err error) {
	input, _ := cmd.Root().Reader.(*os.File)
	if input == nil {
		input = os.Stdin
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	source, err := cancelreader.NewReader(input)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := source.Close(); closeErr != nil {
			err = &localcommands.LocalError{Message: "Could not restore terminal input. No action was sent.", Cause: closeErr}
		}
	}()
	stopped := make(chan struct{})
	cancel := context.AfterFunc(ctx, func() { source.Cancel(); close(stopped) })
	defer func() {
		if !cancel() {
			<-stopped
		}
	}()
	style := listview.NewFieldStyle(terminal.ColorProfile(os.Stderr, os.Environ(), true), os.Getenv("COLORFGBG"))
	if _, err := fmt.Fprintf(os.Stderr, "%s %s? %s ", target.Verb, target.Target, style.Label("[y/N]")); err != nil {
		return err
	}
	yes, err := readConfirmation(source, os.Stderr)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		if _, writeErr := fmt.Fprintln(os.Stderr); writeErr != nil {
			return writeErr
		}
		return cli.Exit(&localcommands.LocalError{Message: "Canceled. Nothing was deleted."}, 130)
	}
	if err != nil {
		return err
	}
	if !yes {
		return errDeclined
	}
	return nil
}

// Read a complete answer. A partial answer at EOF never grants consent.
func readConfirmation(input io.Reader, output io.Writer) (bool, error) {
	reader := bufio.NewReader(input)
	var answer [3]byte
	length := 0
	for {
		c, err := reader.ReadByte()
		if errors.Is(err, io.EOF) || c == 4 || c == 26 {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if c == 3 {
			return false, context.Canceled
		}
		if c == '\n' || c == '\r' {
			if runtime.GOOS == "windows" {
				if _, err := fmt.Fprintln(output); err != nil {
					return false, err
				}
			}
			if length > len(answer) {
				return false, nil
			}
			reply := string(answer[:length])
			return strings.EqualFold(reply, "y") || strings.EqualFold(reply, "yes"), nil
		}
		// The Windows cancel reader disables console line editing and echo.
		if runtime.GOOS == "windows" && (c == 8 || c == 127) && length > 0 {
			length--
			if _, err := io.WriteString(output, "\b \b"); err != nil {
				return false, err
			}
			continue
		}
		if length < len(answer) {
			answer[length] = c
		}
		length++
		if runtime.GOOS == "windows" && c >= 32 && c < 127 {
			if _, err := output.Write([]byte{c}); err != nil {
				return false, err
			}
		}
	}
}
