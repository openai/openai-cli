package fileperms

import (
	"os/exec"
	"testing"
)

// GrantRead gives another principal read access without changing POSIX modes.
func GrantRead(t *testing.T, path string, inherit bool) {
	t.Helper()
	grant := "everyone allow read"
	if inherit {
		grant += ",file_inherit,directory_inherit"
	}
	if out, err := exec.Command("/bin/chmod", "+a", grant, path).CombinedOutput(); err != nil {
		t.Fatalf("grant read access: %v: %s", err, out)
	}
}
