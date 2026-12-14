package schema

import (
	"os"

	"github.com/openai/openai-cli/internal/darwinacl"
)

// macOS ACLs can grant access independently of mode bits.
func privateACL(file *os.File) bool {
	return darwinacl.Check(file, darwinacl.DenyOnly) == nil
}
