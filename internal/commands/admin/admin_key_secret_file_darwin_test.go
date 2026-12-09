package admin

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestAdminKeySecretFileRejectsInheritedDarwinACL(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	testOutput, err := exec.Command("/bin/chmod", "+a", "everyone allow read,file_inherit", dir).CombinedOutput()
	require.NoError(t, err, "%s", testOutput)

	path := filepath.Join(dir, "key.json")
	_, err = reserveAdminKeySecretFile(path)
	require.ErrorIs(t, err, errAdminKeySecretPermissions)
	_, err = os.Lstat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
}
