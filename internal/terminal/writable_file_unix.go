//go:build !windows

package terminal

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsWritableFile checks an open file's access mode without writing to it.
func IsWritableFile(file *os.File) bool {
	fd := file.Fd()
	flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE == unix.O_RDONLY {
		return false
	}
	// Reject destinations with a known closed reader. A full pipe may drain later.
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	_, err = unix.Poll(poll, 0)
	return err == nil && poll[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) == 0
}
