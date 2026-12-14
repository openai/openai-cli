package output

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSaveNewFileProtectsDestination(t *testing.T) {
	for _, kind := range []string{"regular", "directory", "dangling symlink", "late arrival"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "result")
			switch kind {
			case "regular":
				require.NoError(t, os.WriteFile(path, []byte("keep"), 0o600))
			case "directory":
				require.NoError(t, os.Mkdir(path, 0o700))
			case "dangling symlink":
				if err := os.Symlink(filepath.Join(dir, "missing"), path); err != nil {
					t.Skipf("cannot create test symlink: %v", err)
				}
			}
			err := SaveNewFile(t.Context(), path, func(w io.Writer) error {
				require.Equal(t, "late arrival", kind, "existing paths must fail before writing")
				_, err := io.WriteString(w, "new")
				require.NoError(t, err)
				return os.WriteFile(path, []byte("keep"), 0o600)
			})
			require.ErrorIs(t, err, os.ErrExist)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
			if kind == "regular" || kind == "late arrival" {
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, "keep", string(data))
			}
		})
	}
}

func TestSaveNewFileDetectsDirectorySwap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows can prevent renaming an open directory")
	}
	root := t.TempDir()
	dir, moved := filepath.Join(root, "target"), filepath.Join(root, "moved")
	require.NoError(t, os.Mkdir(dir, 0o700))
	err := SaveNewFile(t.Context(), filepath.Join(dir, "result"), func(w io.Writer) error {
		_, err := io.WriteString(w, "private")
		require.NoError(t, err)
		require.NoError(t, os.Rename(dir, moved))
		return os.Mkdir(dir, 0o700)
	})
	require.ErrorIs(t, err, ErrDownloadDestinationChanged)
	requireEmptySaveDirectory(t, moved)
	requireEmptySaveDirectory(t, dir)
}

func TestSaveNewFileCleansUpWhileProducerIsBlocked(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	err := SaveNewFile(ctx, filepath.Join(dir, "result"), func(w io.Writer) error {
		_, err := io.WriteString(w, "private")
		require.NoError(t, err)
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		cancel()
		// A diagnostic may still be blocked when the caller interrupts.
		require.Eventually(t, func() bool {
			files, err := os.ReadDir(dir)
			return err == nil && len(files) == 0
		}, 3*time.Second, 10*time.Millisecond)
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	requireEmptySaveDirectory(t, dir)
}

func TestSaveNewFileDiscardsPartialData(t *testing.T) {
	dir := t.TempDir()
	failure := errors.New("page two failed")
	err := SaveNewFile(t.Context(), filepath.Join(dir, "result"), func(w io.Writer) error {
		_, err := io.WriteString(w, "private")
		require.NoError(t, err)
		return failure
	})
	require.ErrorIs(t, err, failure)
	requireEmptySaveDirectory(t, dir)
}

func TestSaveNewFileRejectsModifiedContents(t *testing.T) {
	for _, change := range []string{"same size", "truncated", "appended"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			err := SaveNewFile(t.Context(), filepath.Join(dir, "result"), func(w io.Writer) error {
				_, err := io.WriteString(w, "original")
				require.NoError(t, err)
				files, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Len(t, files, 1)
				stage := filepath.Join(dir, files[0].Name())
				contents := map[string]string{"same size": "modified", "truncated": "", "appended": "original-extra"}[change]
				if err := os.WriteFile(stage, []byte(contents), 0o600); err != nil {
					t.Skipf("OS denied the concurrent write: %v", err)
				}
				return nil
			})
			require.ErrorIs(t, err, ErrDownloadDestinationChanged)
			requireEmptySaveDirectory(t, dir)
		})
	}
}

func TestSaveNewFileKeepsInterruptionDuringVerification(t *testing.T) {
	for _, reason := range []error{context.Canceled, context.DeadlineExceeded} {
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(reason)
		file, err := os.CreateTemp(t.TempDir(), "stage")
		require.NoError(t, err)
		failure := unpublishedFileError(errors.Join(verifyNewFile(ctx, file, nil), file.Close()))
		require.ErrorIs(t, failure, reason)
		var storage *DownloadSaveError
		require.False(t, errors.As(failure, &storage), "interruption must not suggest a storage failure")
	}
}

func requireEmptySaveDirectory(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
