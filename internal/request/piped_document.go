package request

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"

	cliinput "github.com/openai/openai-cli/internal/input"
)

const (
	maxPipedInputEnv           = "OPENAI_MAX_PIPED_INPUT_BYTES"
	defaultUntrustedPipedBytes = 64 << 20
)

var (
	ErrInvalidPipedInputBudget = errors.New("OPENAI_MAX_PIPED_INPUT_BYTES must be a positive byte count")
	ErrPipedInputTooLarge      = errors.New("piped request exceeds its byte limit")
)

func readPipedDocument(ctx context.Context, src io.Reader, untrusted bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if file, ok := src.(*os.File); ok && ctx.Done() != nil {
		src = cliinput.NewBorrowedFileReader(ctx, file)
	}
	var reader io.Reader = pipedDocumentReader{ctx, src}
	var limited *io.LimitedReader
	var size int64
	if setting, ok := os.LookupEnv(maxPipedInputEnv); ok {
		var err error
		size, err = strconv.ParseInt(setting, 10, 64)
		if err != nil || size <= 0 {
			return nil, ErrInvalidPipedInputBudget
		}
	} else if untrusted {
		size = defaultUntrustedPipedBytes
	}
	if size > 0 {
		limited = &io.LimitedReader{R: reader, N: size}
		reader = limited
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if limited != nil && limited.N == 0 {
		// Probe separately so even a maximum int64 budget cannot overflow.
		var marker [1]byte
		_, err = io.ReadFull(limited.R, marker[:])
		if err == nil {
			return nil, ErrPipedInputTooLarge
		}
		if err != io.EOF {
			return nil, err
		}
	}
	return data, ctx.Err()
}

type pipedDocumentReader struct {
	ctx context.Context
	src io.Reader
}

func (r pipedDocumentReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}
