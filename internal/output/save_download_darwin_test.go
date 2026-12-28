package output

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaDownloadFallback(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	safe := fileperms.PrivateTempDir(t)
	path := filepath.Join(dir, "existing")
	require.NoError(t, os.WriteFile(path, []byte("initial"), 0600))
	fileperms.GrantRead(t, dir, true)
	t.Setenv("TMPDIR", dir)
	_, err := WriteManagedDownloadResponse(&http.Response{Body: io.NopCloser(strings.NewReader("payload"))}, path,
		func(context.Context, io.Writer, io.Reader) error {
			t.Fatal("copy started with both staging directories exposed")
			return nil
		})
	require.Error(t, err)
	requireNoDownloadStages(t, dir)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "initial", string(got))

	t.Setenv("TMPDIR", safe)
	_, err = WriteManagedDownloadResponse(&http.Response{Body: io.NopCloser(strings.NewReader("payload"))}, path,
		func(ctx context.Context, dst io.Writer, src io.Reader) error {
			requireNoDownloadStages(t, dir)
			return CopyDownloadData(ctx, dst, src)
		})
	require.NoError(t, err)
	requireNoDownloadStages(t, safe)
	got, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "payload", string(got))
}
