package admin

import (
	"os"

	"github.com/openai/openai-cli/internal/darwinacl"
)

// Darwin ACLs can grant access independently of POSIX mode bits.
func checkAdminKeySecretACL(file *os.File) error {
	if err := darwinacl.Check(file, darwinacl.DenyOnly); err != nil {
		return errAdminKeySecretPermissions
	}
	return nil
}
