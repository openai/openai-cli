//go:build !windows

package output

import "syscall"

func isPipeErrno(errno syscall.Errno) bool {
	return errno == syscall.EPIPE
}
