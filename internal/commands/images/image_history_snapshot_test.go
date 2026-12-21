package images

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/request"
	"github.com/stretchr/testify/require"
)

func historyEditForTest(t *testing.T, file imageHistoryFile) (*imagePickerInline, tea.Cmd) {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("HOME", cache)
	panel := &imageHistoryPanel{mode: "list"}
	panel.setEntries([]imageHistoryEntry{{Files: []imageHistoryFile{file}}})
	p := &imagePickerInline{model: pickerForTest(t), workspace: &imagePickerWorkspace{context: t.Context(), history: panel}}
	handled, cmd := p.historyKey("e")
	require.True(t, handled)
	require.NotNil(t, cmd)
	return p, cmd
}

func TestHistoryEditUsesVerifiedBytes(t *testing.T) {
	file := historyTestImage(t)
	original, err := os.ReadFile(file.Path)
	require.NoError(t, err)
	p, verify := historyEditForTest(t, file)
	msg := verify()
	// Replace the original after verification, while the user reviews the edit.
	require.NoError(t, os.Rename(file.Path, file.Path+".old"))
	require.NoError(t, os.WriteFile(file.Path, append(original, []byte("different image")...), 0600))
	p.historyMessages(msg)
	require.Nil(t, p.workspace.history)
	require.Empty(t, p.model.result.Args)
	source := pickerArg(t, p.model.settings.args(), "--image")
	upload, err := request.OpenFileUpload(source)
	require.NoError(t, err)
	got, err := io.ReadAll(upload.Reader)
	require.NoError(t, err)
	require.NoError(t, upload.Close())
	require.Equal(t, original, got)
	require.NotEqual(t, file.Path, source)
	require.Equal(t, ".png", filepath.Ext(source))
	if runtime.GOOS != "windows" {
		for _, name := range []string{source, filepath.Dir(source)} {
			info, err := os.Stat(name)
			require.NoError(t, err)
			require.Zero(t, info.Mode().Perm()&0077)
		}
	}
}

func TestHistoryEditDiscardsUnusedCopies(t *testing.T) {
	for _, scenario := range []string{"changed", "canceled", "superseded"} {
		t.Run(scenario, func(t *testing.T) {
			file := historyTestImage(t)
			p, verify := historyEditForTest(t, file)
			before := p.model.settings
			if scenario == "changed" {
				require.NoError(t, os.WriteFile(file.Path, []byte("changed"), 0600))
			}
			if scenario == "canceled" {
				p.historyKey("esc")
			}
			msg := verify()
			if scenario == "superseded" {
				p.closeImageHistory()
			}
			p.historyMessages(msg)
			require.Equal(t, before, p.model.settings)
			cache, err := os.UserCacheDir()
			require.NoError(t, err)
			require.Eventually(t, func() bool {
				entries, err := os.ReadDir(filepath.Join(cache, "openai", "image-attachments"))
				return err == nil && len(entries) == 0
			}, 2*time.Second, 10*time.Millisecond)
		})
	}
}
