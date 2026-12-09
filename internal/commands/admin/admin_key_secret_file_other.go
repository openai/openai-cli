//go:build !darwin && !linux && !windows

package admin

import "os"

func checkAdminKeySecretParent(*os.File) error { return errAdminKeySecretPermissions }

func checkAdminKeySecretFile(*os.File, os.FileInfo) error { return errAdminKeySecretPermissions }
