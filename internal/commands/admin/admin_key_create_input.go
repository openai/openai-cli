package admin

import (
	"context"
	"errors"
	"io"
	"os"

	cliinput "github.com/openai/openai-cli/internal/input"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

func (creation keyCreation) prepareRequest(ctx context.Context, cmd *cli.Command, policy Options, observe func([]byte)) ([]option.RequestOption, error) {
	if ctx.Err() != nil {
		return nil, creation.canceled(ctx, "not_sent")
	}
	var stdin io.Reader = os.Stdin
	var input *adminKeyRequestInput
	if cliinput.BorrowedFileReadCancelable(os.Stdin) {
		requestCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		input = &adminKeyRequestInput{ctx: requestCtx, cancel: cancel}
		defer input.finish()
		stdin, ctx = input, requestCtx
	}
	options, err := policy.PrepareKeyCreate(cmd, stdin, observe)
	if input != nil {
		input.finish()
	}
	if ctx.Err() != nil {
		return nil, creation.canceled(ctx, "not_sent")
	}
	if err == nil {
		return options, nil
	}
	var missingCredentials *CredentialsError
	if errors.As(err, &missingCredentials) {
		return nil, creation.failure("credential_unavailable", "not_sent", "An Admin API key is required.",
			"Set OPENAI_ADMIN_KEY to an existing Admin API key.", 1)
	}
	return nil, creation.failure("request_input_invalid", "not_sent", "Could not prepare the "+creation.requestLabel()+" request.",
		"Check the request input with "+creation.help+".", 3)
}

// Subscribe only while consuming pollable stdin. Keep default signal handling
// during other preparation, which can open or read a blocking named file.
type adminKeyRequestInput struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	watch  context.Context
	reader io.Reader
	stop   func()
}

func (input *adminKeyRequestInput) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if input.reader == nil {
		input.watch, input.stop = clioutput.DownloadSignalContext(input.ctx)
		input.reader = cliinput.NewBorrowedFileReader(input.watch, os.Stdin)
	} else if input.stop == nil {
		return 0, io.EOF
	}
	n, err := input.reader.Read(data)
	if err != nil {
		input.finish()
		if canceled := input.ctx.Err(); canceled != nil {
			return n, canceled
		}
	}
	return n, err
}

func (input *adminKeyRequestInput) finish() {
	if input.stop == nil {
		return
	}
	input.stop()
	input.stop = nil
	var interrupted *clioutput.DownloadSignalError
	if cause := context.Cause(input.watch); errors.As(cause, &interrupted) {
		input.cancel(cause)
	}
}
