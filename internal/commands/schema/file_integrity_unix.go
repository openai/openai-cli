//go:build !windows

package schema

import (
	"os"
	"syscall"
)

// An empty signature means that the file cannot safely receive schema bytes.
func fileProtection(file *os.File) string {
	info, err := file.Stat()
	if err != nil || info.Mode() != 0o600 {
		return ""
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) || !privateACL(file) {
		return ""
	}
	return "0600"
}
