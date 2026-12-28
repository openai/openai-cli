//go:build !darwin && !windows

package privatefile

import "os"

// Check supplements the caller's POSIX mode and identity checks on platforms
// with additional access controls independent of the mode.
func Check(*os.File) error { return nil }
