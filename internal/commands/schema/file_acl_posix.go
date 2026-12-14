//go:build !darwin && !windows

package schema

import "os"

// POSIX ACLs restrict inherited grants to the mode bits.
func privateACL(*os.File) bool { return true }
