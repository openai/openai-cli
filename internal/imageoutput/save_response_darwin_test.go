package imageoutput

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaImagePreflight(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	require.NoError(t, os.Chmod(dir, 0300))
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	_, err := ResolveDirectory(dir)
	require.NoError(t, err)
	require.NoError(t, CheckName(t.Context(), dir, "selected"))
	require.NoError(t, os.Chmod(dir, 0700))
	fileperms.GrantRead(t, dir, true)
	_, err = ResolveDirectory(dir)
	require.Error(t, err)
	require.Error(t, CheckName(t.Context(), dir, "selected"))
	_, err = SaveResponse(t.Context(), []byte(`{"data":[{"b64_json":"iVBORw0KGgo="}]}`), dir, "selected")
	require.Error(t, err)
	_, err = os.Stat(filepath.Join(dir, "selected.png"))
	require.ErrorIs(t, err, os.ErrNotExist)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}
