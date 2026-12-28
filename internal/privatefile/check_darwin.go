package privatefile

import (
	"os"
	"syscall"

	"github.com/openai/openai-cli/internal/darwinacl"
)

// Check rejects inherited grants even when the POSIX mode is owner-only.
func Check(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return errPermissions
	}
	return darwinacl.Check(file, darwinacl.DenyOnly)
}
