package images

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImageReceiptPath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	// Get the same absolute directory spelling as the writer after Chdir.
	file, err := filepath.Abs(filepath.Join("images", "result-2.png"))
	require.NoError(t, err)
	relative := filepath.Join("images", "result-2.png")
	absolute := imageReceiptPath(t.Context(), "", file)
	require.Contains(t, absolute, "result-2.png")
	require.NotEqual(t, relative, absolute)
	require.Equal(t, absolute, imageReceiptPath(t.Context(), "elsewhere", file))
	require.Equal(t, absolute, imageReceiptPath(t.Context(), filepath.Dir(file), file))
	require.Equal(t, absolute, imageReceiptPath(t.Context(), "~/images", file))
	for _, dir := range []string{"images", "./images"} {
		shown := imageReceiptPath(t.Context(), dir, file)
		require.Equal(t, relative, strings.Trim(strings.ReplaceAll(shown, `\\`, `\`), `"'`))
	}

	unsafe, err := filepath.Abs(filepath.Join("line\nbreak\x1b", "result-2.png"))
	require.NoError(t, err)
	shown := imageReceiptPath(t.Context(), "line\nbreak\x1b", unsafe)
	require.NotContains(t, shown, "\n")
	require.NotContains(t, shown, "\x1b")
	require.Contains(t, shown, "result-2.png")
}
