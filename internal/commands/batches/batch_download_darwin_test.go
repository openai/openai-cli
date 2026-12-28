package batches

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaBatchDownload(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	path := filepath.Join(dir, "results.jsonl")
	fileperms.GrantRead(t, dir, true)
	closed := false
	_, err := writeBatchDownload(t.Context(), path, batchDownloadReader{
		read: func([]byte) (int, error) {
			t.Fatal("read the response before rejecting an exposed stage")
			return 0, io.EOF
		},
		close: func() error { closed = true; return nil },
	})
	require.Error(t, err)
	require.True(t, closed)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)

	safe := filepath.Join(fileperms.PrivateTempDir(t), "result")
	_, err = writeBatchDownload(t.Context(), safe, io.NopCloser(strings.NewReader("synthetic")))
	require.NoError(t, err)
	_, err = writeBatchDownload(t.Context(), safe, io.NopCloser(strings.NewReader("other")))
	require.Error(t, err)
	data, err := os.ReadFile(safe)
	require.NoError(t, err)
	require.Equal(t, "synthetic", string(data))
}
