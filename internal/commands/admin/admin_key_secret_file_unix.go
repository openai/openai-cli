//go:build darwin || linux

package admin

import (
	"os"
	"syscall"
)

func checkAdminKeySecretFile(file *os.File, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || info.Mode().Perm() != 0o600 {
		return errAdminKeySecretPermissions
	}
	return checkAdminKeySecretACL(file)
}

func checkAdminKeySecretParent(parent *os.File) error {
	info, err := parent.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != uint32(os.Geteuid()) && stat.Uid != 0) ||
		(info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0) {
		return errAdminKeySecretPermissions
	}
	return checkAdminKeySecretACL(parent)
}
