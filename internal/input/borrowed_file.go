package input

import (
	"context"
	"io"
	"os"
)

// NewBorrowedFileReader reads a caller-owned file without closing it or changing
// its mode. For pipes and sockets, the caller must own the only active reader.
func NewBorrowedFileReader(ctx context.Context, file *os.File) io.Reader {
	return borrowedFileReader{ctx: ctx, file: file}
}

type borrowedFileReader struct {
	ctx  context.Context
	file *os.File
}

func (reader borrowedFileReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return readBorrowedFile(reader.ctx, reader.file, data)
}
