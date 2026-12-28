//go:build windows || darwin

package audiohistory

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaAudioHistory(t *testing.T) {
	for _, target := range []string{"root", "entry", "audio", "manifest.json"} {
		t.Run(target, func(t *testing.T) {
			store := Store{Directory: filepath.Join(t.TempDir(), "history")}
			entry := testCapture(t, store, "synthetic recording")
			path := store.Directory
			if target != "root" {
				path = filepath.Join(path, entry.ID)
				if target != "entry" {
					path = filepath.Join(path, target)
				}
			}
			fileperms.GrantRead(t, path, false)
			items, err := store.List(t.Context())
			require.ErrorIs(t, err, ErrInvalid)
			require.Empty(t, items)
			snapshot, err := store.Open(t.Context(), entry.ID)
			require.ErrorIs(t, err, ErrInvalid)
			require.Nil(t, snapshot)
			if target == "root" {
				_, err = store.Capture(t.Context(), io.NopCloser(strings.NewReader("new")), testSettings())
				require.ErrorIs(t, err, ErrInvalid)
			}
		})
	}
}

func TestPrivateMediaAudioPreference(t *testing.T) {
	store := Store{Directory: filepath.Join(t.TempDir(), "history")}
	require.NoError(t, store.SetAutoplay(true))
	fileperms.GrantRead(t, filepath.Join(store.Directory, autoplayMarker), false)
	enabled, err := store.Autoplay()
	require.ErrorIs(t, err, ErrInvalid)
	require.False(t, enabled)
}
