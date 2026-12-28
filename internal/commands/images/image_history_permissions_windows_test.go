package images

import (
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaImageSharedConfig(t *testing.T) {
	store := imageHistoryStore{t.TempDir(), "test-scope"}
	fileperms.GrantRead(t, store.parent, true)
	entry := imageHistoryEntry{Operation: "generate", Files: []imageHistoryFile{historyTestImage(t)}}
	require.NoError(t, store.record(t.Context(), entry))
	items, err := store.list(t.Context(), false)
	require.NoError(t, err)
	require.Len(t, items, 1)
	history := filepath.Join(store.parent, "image-history")
	scope := filepath.Join(history, store.scope)
	for _, path := range []string{history, scope, filepath.Join(scope, items[0].ID+".json"), filepath.Join(scope, ".retention")} {
		fileperms.AssertPrivatePath(t, path)
	}
}
