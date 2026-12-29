package output

import (
	"syscall"

	"golang.org/x/sys/windows"
)

func isPipeErrno(errno syscall.Errno) bool {
	// Native pipe writes can report either code when the reader exits.
	return errno == syscall.EPIPE || errno == windows.ERROR_NO_DATA || errno == windows.ERROR_BROKEN_PIPE
}
