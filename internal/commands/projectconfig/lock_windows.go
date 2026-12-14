package projectconfig

import (
	"os"

	"golang.org/x/sys/windows"
)

const readFlags = 0

// Windows inherits the configuration directory's ACL.
func private(os.FileInfo) bool     { return true }
func singleLink(os.FileInfo) bool  { return true }
func syncDirectory(*os.Root) error { return nil }
func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
