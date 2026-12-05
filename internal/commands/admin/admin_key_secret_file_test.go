//go:build darwin || linux || windows

package admin

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestAdminKeySecretFileDelivery(t *testing.T) {
	path := filepath.Join(fileperms.PrivateTempDir(t), "key.json")
	dest, err := reserveAdminKeySecretFile(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dest.finish(false)) })
	if runtime.GOOS != "windows" {
		info, err := dest.file.Stat()
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	data := []byte(`{"id":"fake-key-id","value":"synthetic-admin-key"}`)
	require.NoError(t, dest.deliver(data))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, data, got)
}

func TestAdminKeySecretFileExistingTarget(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	path := filepath.Join(dir, "existing")
	data := []byte("existing data")
	require.NoError(t, os.WriteFile(path, data, 0o600))

	t.Run("regular", func(t *testing.T) {
		_, err := reserveAdminKeySecretFile(path)
		require.Error(t, err)
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, data, got)
	})
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(dir, "existing-link")
		if err := os.Symlink(path, link); err != nil {
			t.Skipf("platform cannot create a test symlink: %v", err)
		}
		_, err := reserveAdminKeySecretFile(link)
		require.Error(t, err)
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, data, got)
	})
}

func TestAdminKeySecretFileResolvesParentBeforeCleaning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tests POSIX symlink traversal before resolving dot-dot")
	}
	dir := t.TempDir()
	parent := filepath.Join(dir, "parent")
	child := filepath.Join(parent, "child")
	require.NoError(t, os.MkdirAll(child, 0o700))
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(child, link))

	path := link + "/../key.json"
	resolved := filepath.Join(parent, "key.json")
	dest, err := reserveAdminKeySecretFile(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dest.finish(false)) })
	info, err := os.Lstat(path)
	require.NoError(t, err)
	target, err := os.Lstat(resolved)
	require.NoError(t, err)
	require.True(t, os.SameFile(info, target))
	_, err = os.Lstat(filepath.Clean(path))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestAdminKeySecretFileRejectsUnprotectedParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tests POSIX directory mode bits")
	}
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o777))
	path := filepath.Join(dir, "key.json")
	_, err := reserveAdminKeySecretFile(path)
	require.ErrorIs(t, err, errAdminKeySecretPermissions)
	_, err = os.Lstat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestAdminKeySecretFileReplacement(t *testing.T) {
	dir := fileperms.PrivateTempDir(t)
	path := filepath.Join(dir, "key.json")
	dest, err := reserveAdminKeySecretFile(path)
	require.NoError(t, err)
	if err := os.Rename(path, path+".original"); err != nil {
		require.NoError(t, dest.finish(false))
		t.Skipf("platform cannot rename this open test file: %v", err)
	}
	data := []byte("replacement data")
	require.NoError(t, os.WriteFile(path, data, 0o600))

	require.ErrorIs(t, dest.deliver([]byte("synthetic-admin-key")), errAdminKeySecretChanged)
	require.ErrorIs(t, dest.finish(true), errAdminKeySecretChanged)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, data, got)
	got, err = os.ReadFile(path + ".original")
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestAdminKeySecretFileReservationCleanup(t *testing.T) {
	t.Run("before dispatch", func(t *testing.T) {
		path := filepath.Join(fileperms.PrivateTempDir(t), "key.json")
		dest, err := reserveAdminKeySecretFile(path)
		require.NoError(t, err)
		require.NoError(t, dest.finish(true))
		_, err = os.Lstat(path)
		require.ErrorIs(t, err, os.ErrNotExist)
	})
	t.Run("after dispatch", func(t *testing.T) {
		path := filepath.Join(fileperms.PrivateTempDir(t), "key.json")
		dest, err := reserveAdminKeySecretFile(path)
		require.NoError(t, err)
		require.NoError(t, dest.finish(false))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Empty(t, got)
	})
}
