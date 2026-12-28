package audio

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestPrivateMediaTranslationExport(t *testing.T) {
	safe, shared := fileperms.PrivateTempDir(t), fileperms.PrivateTempDir(t)
	fileperms.GrantRead(t, shared, true)
	t.Setenv("TMPDIR", shared)
	_, err := newTerminalTranslationStage()
	require.Error(t, err)
	t.Setenv("TMPDIR", safe)
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	_, err = stage.files[2].WriteString("synthetic transcript")
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	recording := terminalTranslationResult{stage: stage, TranslationPath: filepath.Join(stage.directory, "translation.txt")}
	_, err = saveTerminalTranslation(t.Context(), recording, shared)
	require.Error(t, err)
	files, err := os.ReadDir(shared)
	require.NoError(t, err)
	require.Empty(t, files)
	dest, err := saveTerminalTranslation(t.Context(), recording, safe)
	require.NoError(t, err)
	body, err := os.ReadFile(filepath.Join(dest, "translation.txt"))
	require.NoError(t, err)
	require.Equal(t, "synthetic transcript", string(body))
}
