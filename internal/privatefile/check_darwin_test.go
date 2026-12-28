package privatefile

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaDarwinACL(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer root.Close()
	f, err := Create(root, "initial")
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, exec.Command("/bin/chmod", "+a", "everyone deny write", f.Name()).Run())
	require.NoError(t, Check(f))
	fileperms.GrantRead(t, f.Name(), false)
	// The descriptor still names the original inode after a path swap.
	require.NoError(t, root.Rename("initial", "old"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "initial"), nil, 0600))
	require.Error(t, Check(f))

	fileperms.GrantRead(t, dir, true)
	_, err = Create(root, "exposed")
	require.Error(t, err)
	_, err = os.Lstat(filepath.Join(dir, "exposed"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
