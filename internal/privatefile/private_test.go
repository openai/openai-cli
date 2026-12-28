package privatefile

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivateMediaLeafCollision(t *testing.T) {
	parent := t.TempDir()
	path, root, err := TempDir(parent, "media-")
	require.NoError(t, err)
	defer root.Close()
	require.Equal(t, parent, filepath.Dir(path))
	file, err := Create(root, "result")
	require.NoError(t, err)
	_, err = file.WriteString("original")
	require.NoError(t, err)
	require.NoError(t, file.Close())
	if runtime.GOOS != "windows" {
		for _, name := range []string{".", "result"} {
			info, err := root.Stat(name)
			require.NoError(t, err)
			require.Zero(t, info.Mode().Perm()&0077)
		}
	}
	for _, name := range []string{"result", "link"} {
		if name == "link" {
			if err := root.Symlink("result", name); err != nil {
				if runtime.GOOS == "windows" {
					continue
				}
				t.Fatal(err)
			}
		}
		_, err = Create(root, name)
		require.Error(t, err)
		_, err = CreatePath(filepath.Join(path, name))
		require.Error(t, err)
		content, err := root.ReadFile("result")
		require.NoError(t, err)
		require.Equal(t, "original", string(content))
	}
}
