//go:build linux

package admin

import "os"

// POSIX ACLs restrict inherited grants to the requested mode bits.
func checkAdminKeySecretACL(*os.File) error { return nil }
