package audiohistory

import (
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaAudioSharedCache(t *testing.T) {
	cache := t.TempDir()
	fileperms.GrantRead(t, cache, true)
	store := Store{Directory: filepath.Join(cache, "openai", "audio")}
	entry := testCapture(t, store, "synthetic recording")
	for _, relative := range []string{".", entry.ID, entry.ID + "/audio", entry.ID + "/manifest.json"} {
		fileperms.AssertPrivatePath(t, filepath.Join(store.Directory, relative))
	}
	snapshot, err := store.Open(t.Context(), entry.ID)
	require.NoError(t, err)
	fileperms.AssertPrivate(t, snapshot.File)
	require.NoError(t, snapshot.Close())
}
