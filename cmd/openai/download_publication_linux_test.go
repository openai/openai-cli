package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/output"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestNewDownloadPublicationOnLinux(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "download")
	payload := []byte("synthetic\x00download\xff")
	response := &http.Response{Body: io.NopCloser(bytes.NewReader(payload))}
	var filesystem unix.Statfs_t
	var stage os.FileInfo
	receipt, err := output.WriteManagedDownloadResponse(response, path, func(ctx context.Context, destination io.Writer, source io.Reader) error {
		file := destination.(*os.File)
		var err error
		stage, err = file.Stat()
		if err != nil {
			return err
		}
		if err := unix.Fstatfs(int(file.Fd()), &filesystem); err != nil {
			return err
		}
		return output.CopyDownloadData(ctx, destination, source)
	})
	require.NoError(t, err)
	require.Equal(t, "Wrote output to: "+path, receipt)
	final, err := os.Stat(path)
	require.NoError(t, err)
	sharedInode := os.SameFile(stage, final)
	if filesystem.Type == 0x53464846 { // wslfs
		require.False(t, sharedInode, "wslfs must publish an independent destination")
	} else if err := os.Link(path, filepath.Join(directory, "link-control")); err == nil {
		require.True(t, sharedInode, "preserve atomic hardlink publication where supported")
	}
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, payload, actual)
	t.Logf("filesystem=%#x shared_staging_inode=%t verified_bytes=%d", filesystem.Type, sharedInode, len(actual))
}
