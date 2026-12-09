package batches

import (
	"context"
	"os"

	cliinput "github.com/openai/openai-cli/internal/input"
)

// Batch borrows process stdin. Parsing stays synchronous and retains the same
// exclusive-consumer requirement as other whole-request input.
type batchRequestInput struct {
	ctx  context.Context
	file *os.File
}

func (input batchRequestInput) Read(data []byte) (int, error) {
	return cliinput.NewBorrowedFileReader(input.ctx, input.file).Read(data)
}
