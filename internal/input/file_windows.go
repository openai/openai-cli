package input

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"time"
)

// ReadFile on Windows retains existing synchronous behavior. The caller's
// handle remains borrowed; cancellation does not close it or change its mode.
func ReadFile(_ context.Context, file *os.File, data []byte) (int, error) {
	return file.Read(data)
}

// BorrowedFileReadCancelable reports whether the borrowed reader can wait for
// data without blocking on a native console read.
func BorrowedFileReadCancelable(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeNamedPipe != 0
}

func readBorrowedFile(ctx context.Context, file *os.File, data []byte) (int, error) {
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		return file.Read(data)
	}
	connection, err := file.SyscallConn()
	if err != nil {
		return 0, err
	}
	// Process stdin uses a synchronous Windows handle. Peek before reading so
	// cancellation never needs to close that borrowed handle or change its mode.
	// Control avoids Fd(), which can disassociate an overlapped handle from IOCP.
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		var available uint32
		var peekErr error
		err := connection.Control(func(handle uintptr) {
			available, peekErr = PeekPipe(handle)
		})
		if err != nil {
			if _, fileErr := file.Stat(); fileErr != nil {
				return 0, fileErr
			}
			return 0, err
		}
		if errors.Is(peekErr, syscall.ERROR_BROKEN_PIPE) {
			return 0, io.EOF
		}
		if peekErr != nil {
			return 0, peekErr
		}
		if available > 0 {
			if uint64(available) < uint64(len(data)) {
				data = data[:int(available)]
			}
			return file.Read(data)
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, ctx.Err()
		case <-timer.C:
		}
	}
}
