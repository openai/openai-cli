//go:build !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly && !windows

package projectconfig

import (
	"errors"
	"os"
)

const readFlags = 0

func private(os.FileInfo) bool     { return false }
func singleLink(os.FileInfo) bool  { return true }
func syncDirectory(*os.Root) error { return nil }
func lockFile(*os.File) error {
	return errors.New("Local state locking is unavailable on this platform.")
}
