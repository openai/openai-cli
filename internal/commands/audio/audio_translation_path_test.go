package audio

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTranslationPathCompletion(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	sep := string(filepath.Separator)
	for _, name := range []string{"take 雪.WAV", "take $HOME.oga", ".secret.wav", "take.txt", "take.m3u8", "take\u202e.wav"} {
		require.NoError(t, os.WriteFile(name, []byte("fixture"), 0600))
	}
	require.NoError(t, os.Mkdir("take folder", 0700))
	require.NoError(t, os.WriteFile(filepath.Join("take folder", "clip.aiff"), []byte("fixture"), 0600))

	for _, tc := range []struct {
		draft string
		want  []string
	}{
		{"", []string{"take $HOME.oga", "take folder" + sep, "take 雪.WAV"}},
		{"take ", []string{"take $HOME.oga", "take folder" + sep, "take 雪.WAV"}},
		{"~", []string{"~" + sep}},
		{"." + sep + "take 雪", []string{"." + sep + "take 雪.WAV"}},
		{"~" + sep + "take $", []string{"~" + sep + "take $HOME.oga"}},
		{"take folder" + sep, []string{"take folder" + sep + "clip.aiff"}},
		{filepath.Join(root, "take 雪"), []string{filepath.Join(root, "take 雪.WAV")}},
		{".sec", []string{".secret.wav"}},
		{"none", nil},
	} {
		matches, err := completeTranslationPath(t.Context(), tc.draft)
		require.NoError(t, err, tc.draft)
		require.Equal(t, tc.want, matches, tc.draft)
	}
	require.Equal(t, filepath.Join(root, "take 雪.WAV"), expandTranslationPath("~/take 雪.WAV"))
	require.Equal(t, "$HOME/clip.wav", expandTranslationPath("$HOME/clip.wav"))
	if runtime.GOOS != "windows" {
		require.Equal(t, `~\clip.wav`, expandTranslationPath(`~\clip.wav`))
	}

	for _, draft := range []string{"missing" + sep, "https://example.com/audio", "\x1b[31m"} {
		_, err := completeTranslationPath(t.Context(), draft)
		require.Error(t, err, draft)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := completeTranslationPath(ctx, "")
	require.ErrorIs(t, err, context.Canceled)
}

func TestTranslationPathCompletionSymlinks(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.Mkdir("original", 0700))
	require.NoError(t, os.WriteFile(filepath.Join("original", "clip.wav"), []byte("fixture"), 0600))
	if err := os.Symlink("original", "link dir"); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	require.NoError(t, os.Symlink(filepath.Join("original", "clip.wav"), "link.wav"))
	require.NoError(t, os.Symlink("missing", "link broken.wav"))
	got, err := completeTranslationPath(t.Context(), "link")
	require.NoError(t, err)
	require.Equal(t, []string{"link dir" + string(filepath.Separator), "link.wav"}, got)
	got, err = completeTranslationPath(t.Context(), "link dir"+string(filepath.Separator))
	require.NoError(t, err)
	require.Equal(t, []string{filepath.Join("link dir", "clip.wav")}, got)
}
