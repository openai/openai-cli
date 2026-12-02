//go:build linux

package autocomplete

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPickerPrivateRepairPartialWrite(t *testing.T) {
	const child = "OPENAI_CLI_TEST_PICKER_REPAIR_FILE_LIMIT"
	if os.Getenv(child) != "1" {
		executable, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestPickerPrivateRepairPartialWrite$")
		cmd.Env = []string{child + "=1", "TMPDIR=" + t.TempDir()}
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}

	const limit = 32
	var original syscall.Rlimit
	require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_FSIZE, &original))
	limited := original
	limited.Cur = limit
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limited))
	defer func() { require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &original)) }()

	large := bytes.Repeat([]byte("s"), limit*2)
	for _, tc := range []struct {
		name   string
		script []byte
	}{
		{"stage", large},
		// The small script fits. The marker includes its longer stage name and metadata.
		{"marker", []byte("small script")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			require.NoError(t, err)
			defer root.Close()
			for range 2 {
				published, err := writePickerRepairScript(t.Context(), root, "picker-fixture.bash", tc.script)
				require.ErrorIs(t, err, syscall.EFBIG)
				require.Nil(t, published.info)
				entries, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Empty(t, entries, "failed repair must leave no public file or private staging entry")
			}
		})
	}

	for _, change := range []string{"edited", "replaced"} {
		t.Run(change, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			require.NoError(t, err)
			defer root.Close()
			f, err := root.OpenFile("stage", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			require.NoError(t, err)
			partial, err := finishPickerScriptFile(t.Context(), f, large)
			require.ErrorIs(t, err, syscall.EFBIG)
			prefix, err := root.ReadFile("stage")
			require.NoError(t, err)
			require.Equal(t, large[:limit], prefix)

			if change == "edited" {
				require.NoError(t, root.WriteFile("stage", bytes.Repeat([]byte("e"), limit), 0600))
			} else {
				require.NoError(t, root.WriteFile("next", prefix, 0600))
				require.NoError(t, root.Rename("next", "stage"))
			}
			changed, err := readPickerFile(t.Context(), root, "stage")
			require.NoError(t, err)
			require.Equal(t, change == "edited", os.SameFile(partial.info, changed.info))
			require.ErrorIs(t, removePickerSnapshot(t.Context(), root, "stage", partial), errPickerInstallChanged)
			require.NoError(t, checkPickerSnapshot(t.Context(), root, "stage", changed))
		})
	}
}
