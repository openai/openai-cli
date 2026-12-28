//go:build windows || darwin

package images

import (
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaImageHistory(t *testing.T) {
	for _, target := range []string{"history", "scope", "record"} {
		t.Run(target, func(t *testing.T) {
			store := imageHistoryStore{fileperms.PrivateTempDir(t), "test-scope"}
			entry := imageHistoryEntry{Operation: "generate", Files: []imageHistoryFile{historyTestImage(t)}}
			require.NoError(t, store.record(t.Context(), entry))
			items, err := store.list(t.Context(), false)
			require.NoError(t, err)
			require.Len(t, items, 1)
			path := filepath.Join(store.parent, "image-history")
			if target != "history" {
				path = filepath.Join(path, store.scope)
				if target == "record" {
					path = filepath.Join(path, items[0].ID+".json")
				}
			}
			fileperms.GrantRead(t, path, false)
			items, err = store.list(t.Context(), false)
			require.Error(t, err)
			require.Empty(t, items)
			if target != "record" {
				require.Error(t, store.record(t.Context(), entry))
			}
		})
	}
}

func TestPrivateMediaImageRetention(t *testing.T) {
	store := imageHistoryStore{fileperms.PrivateTempDir(t), "test-scope"}
	entry := imageHistoryEntry{Operation: "generate", Files: []imageHistoryFile{historyTestImage(t)}}
	require.NoError(t, store.record(t.Context(), entry))
	fileperms.GrantRead(t, filepath.Join(store.parent, "image-history", store.scope, ".retention"), false)
	root, err := store.open(false)
	require.NoError(t, err)
	defer root.Close()
	_, err = openImageHistoryFile(root, ".retention")
	require.Error(t, err)
	require.NoError(t, store.record(t.Context(), entry))
	f, err := openImageHistoryFile(root, ".retention")
	require.NoError(t, err)
	require.NoError(t, f.Close())
}
