package imageoutput

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaImageNames(t *testing.T) {
	dir := t.TempDir()
	fileperms.GrantRead(t, dir, true)
	// A shared folder can already contain the longest suffix probe as a directory.
	reserved := filepath.Join(dir, "selected-9223372036854775807.jpeg")
	require.NoError(t, os.Mkdir(reserved, 0700))
	require.NoError(t, CheckName(t.Context(), dir, "selected"))
	require.DirExists(t, reserved)
	occupied := filepath.Join(dir, "selected-2.png")
	require.NoError(t, os.Mkdir(occupied, 0700))
	before, err := os.Lstat(occupied)
	require.NoError(t, err)
	for _, stem := range []string{"", "selected"} {
		saved, err := SaveResponse(t.Context(), []byte(`{"data":[{"b64_json":"iVBORw0KGgo="},{"b64_json":"iVBORw0KGgo="}]}`), dir, stem)
		require.NoError(t, err)
		require.Len(t, saved, 2)
		require.NotEqual(t, saved[0].Path, saved[1].Path)
		if stem != "" {
			require.Equal(t, filepath.Join(dir, "selected.png"), saved[0].Path)
			require.Equal(t, filepath.Join(dir, "selected-3.png"), saved[1].Path)
			after, err := os.Lstat(occupied)
			require.NoError(t, err)
			require.True(t, os.SameFile(before, after))
		}
		for _, image := range saved {
			require.Equal(t, dir, filepath.Dir(image.Path))
			fileperms.AssertPrivatePath(t, image.Path)
		}
	}
}
