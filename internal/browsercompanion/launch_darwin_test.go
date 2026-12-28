package browsercompanion

import (
	"os"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaLaunchFile(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	t.Setenv("TMPDIR", dir)
	path, cleanup, err := LaunchFile("https://synthetic.invalid", "test-token", "proof")
	require.NoError(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(data), "test-token.proof")
	cleanup()
	fileperms.GrantRead(t, dir, true)
	path, cleanup, err = LaunchFile("https://synthetic.invalid", "test-token", "proof")
	require.Error(t, err)
	require.Empty(t, path)
	require.Nil(t, cleanup)
	require.NotContains(t, err.Error(), "test-token")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
