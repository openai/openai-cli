package fileperms

import (
	"os"
	"runtime"
	"testing"
)

// PrivateTempDir makes a test directory owner-only on POSIX, regardless of umask.
func PrivateTempDir(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	if runtime.GOOS == "windows" {
		return path
	}
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
