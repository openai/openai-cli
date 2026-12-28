package browsercompanion

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivateMediaLaunchCleanup(t *testing.T) {
	for _, replaceDirectory := range []bool{false, true} {
		path, cleanup, err := LaunchFile("https://synthetic.invalid", "fake-token", "proof")
		require.NoError(t, err)
		dir := filepath.Dir(path)
		if replaceDirectory {
			if runtime.GOOS == "windows" {
				cleanup()
				continue // Windows may pin the open directory name.
			}
			moved := dir + "-moved"
			require.NoError(t, os.Rename(dir, moved))
			t.Cleanup(func() { _ = os.Remove(moved) })
			path = dir
		} else {
			require.NoError(t, os.Rename(path, path+".old"))
			t.Cleanup(func() { _ = os.Remove(path + ".old"); _ = os.Remove(dir) })
		}
		require.NoError(t, os.WriteFile(path, []byte("replacement"), 0600))
		t.Cleanup(func() { _ = os.Remove(path); _ = os.Remove(dir) })
		cleanup()
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "replacement", string(got))
	}
}
