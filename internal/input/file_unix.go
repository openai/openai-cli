//go:build !windows

package input

import (
	"context"
	"io"
	"os"

	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

// ReadFile preserves the caller's descriptor flags and deadlines.
// Pipe input needs an exclusive consumer: another descriptor or process could
// otherwise drain a blocking pipe between its readiness event and read.
func ReadFile(ctx context.Context, file *os.File, data []byte) (int, error) {
	return readFile(ctx, file, data, false)
}

func readFile(ctx context.Context, file *os.File, data []byte, allowTerminal bool) (int, error) {
	if ctx.Done() == nil || len(data) == 0 {
		return file.Read(data)
	}
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 &&
		(!allowTerminal || !canPollTerminal(file, info.Mode())) {
		return file.Read(data)
	}
	connection, err := file.SyscallConn()
	if err != nil {
		return 0, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, readErr, ready := 0, error(nil), false
		err := connection.Read(func(fd uintptr) bool {
			events := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			_, readErr = unix.Poll(events, 25)
			if readErr == nil {
				readErr = ctx.Err()
			}
			if readErr == nil && events[0].Revents != 0 {
				ready = true
				n, readErr = unix.Read(int(fd), data)
				n = max(0, n)
			}
			// Return after one attempt. RawConn checks caller deadlines and closure
			// again before another callback; it must not enter its unbounded wait.
			return true
		})
		if canceled := ctx.Err(); canceled != nil {
			return n, canceled
		}
		if err != nil {
			// RawConn exposes an internal close error. Stat retains os.File's
			// public ErrClosed identity when the caller closes its input.
			if _, fileErr := file.Stat(); fileErr != nil {
				return 0, fileErr
			}
			return 0, err
		}
		if readErr == unix.EINTR || readErr == unix.EAGAIN || readErr == unix.EWOULDBLOCK {
			continue
		}
		if readErr != nil {
			return 0, readErr
		}
		if !ready {
			continue
		}
		if n == 0 {
			return 0, io.EOF
		}
		return n, nil
	}
}

// BorrowedFileReadCancelable reports whether the borrowed reader can poll the
// descriptor before a blocking read without changing its mode.
func BorrowedFileReadCancelable(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && (info.Mode()&(os.ModeNamedPipe|os.ModeSocket) != 0 || canPollTerminal(file, info.Mode()))
}

func canPollTerminal(file *os.File, mode os.FileMode) bool {
	if mode&os.ModeCharDevice == 0 {
		return false
	}
	connection, err := file.SyscallConn()
	if err != nil {
		return false
	}
	var readyRead bool
	err = connection.Control(func(fd uintptr) {
		mode, err := term.GetState(fd)
		if err == nil {
			// Canonical readiness means a line or EOF. Raw polling needs a
			// one-byte minimum so a ready read cannot wait for further data.
			readyRead = mode.Lflag&unix.ICANON != 0 || (mode.Cc[unix.VMIN] == 1 && mode.Cc[unix.VTIME] == 0)
		}
	})
	return err == nil && readyRead
}

func readBorrowedFile(ctx context.Context, file *os.File, data []byte) (int, error) {
	return readFile(ctx, file, data, true)
}
