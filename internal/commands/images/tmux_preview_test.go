package images

import (
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/openai/openai-cli/internal/terminalimage"
	"github.com/stretchr/testify/require"
)

func TestTmuxPreviewDetectsAttachedClient(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("tmux preview requires macOS or Linux")
	}
	for _, key := range []string{"STY", "ZELLIJ", "SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY", "CI", "NO_COLOR", "FORCE_COLOR", "CLICOLOR"} {
		t.Setenv(key, "")
	}
	t.Setenv("TERM", "tmux-256color")
	t.Setenv("TERM_PROGRAM", "tmux")
	t.Setenv("TMUX", "synthetic")
	t.Setenv("TMUX_PANE", "%17")
	t.Setenv("OPENAI_API_KEY", "sk-fake-not-for-tmux")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const probe = `#!/bin/sh
[ "$TMUX" = synthetic ] && [ -z "$OPENAI_API_KEY" ] || exit 1
[ "$1 $2 $3 $4" = "display-message -p -t %17" ] || exit 1
[ "$5" = '#{pane_tty} #{client_termname} #{client_utf8} #{window_active_clients} #{session_attached} #{window_linked} #{allow-passthrough}' ] || exit 1
echo '/dev/null xterm-ghostty 1 1 1 0 on'
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tmux"), []byte(probe), 0700))
	out, err := os.Open(os.DevNull)
	require.NoError(t, err)
	defer out.Close()
	require.True(t, needsNativeImageOutput(savedImageProtocol("auto", true, os.Getenv)))
	require.False(t, needsNativeImageOutput(savedImageProtocol("off", true, os.Getenv)))
	require.True(t, tmuxPreview(t.Context(), out))
	t.Setenv("SSH_TTY", "/dev/pts/5")
	require.False(t, tmuxPreview(t.Context(), out))
	t.Setenv("SSH_TTY", "")
	t.Setenv("PATH", t.TempDir())
	require.False(t, tmuxPreview(t.Context(), out))
}

func TestTmuxGhosttyPane(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("tmux pane device identity requires a Unix host")
	}
	// Stand in for the matching and mismatched output device without
	// touching a user's tmux server or requiring a controlling terminal.
	out, err := os.Open(os.DevNull)
	require.NoError(t, err)
	defer out.Close()
	for _, value := range []string{"on", "all"} {
		require.True(t, tmuxGhosttyPane(out, "/dev/null xterm-ghostty 1 1 1 0 "+value+"\n"))
	}
	for _, reply := range []string{
		"/dev/null xterm-ghostty 1 1 1 0 off",
		"/dev/null xterm-256color 1 1 1 0 on",
		"/dev/null xterm-ghostty 0 1 1 0 on",
		"/dev/null xterm-ghostty 1 0 1 0 on",
		"/dev/null xterm-ghostty 1 2 2 0 on",
		"/dev/null xterm-ghostty 1 1 2 0 all",
		"/dev/null xterm-ghostty 1 1 1 1 all",
		"/dev/zero xterm-ghostty 1 1 1 0 on",
		"/dev/null xterm-ghostty 1 1 1 0",
		"/dev/null xterm-ghostty 1 1 1 0 on\nother",
		"",
	} {
		require.False(t, tmuxGhosttyPane(out, reply), reply)
	}
	var reply tmuxReply
	_, err = reply.Write(make([]byte, 1025))
	require.ErrorIs(t, err, io.ErrShortBuffer)
}

func TestTmuxGalleryUsesOneImageAcrossClippedRows(t *testing.T) {
	m, w := browserForTest(t, 120, 28)
	entry := recoverySavedImage(t)
	entry.protocol, entry.regionBounds = "tmux", image.Rect(0, 0, 32, 32)
	entry.columns, entry.nativeRows = 36, 18
	key := imagePickerNativeRow{columns: 36, count: 18, region: imagePickerRegion{rows: 18}}
	prepared, err := prepareImageRegion(t.Context(), entry, key)
	require.NoError(t, err)
	entry.rows = prepared.rows
	w.appendImage(entry)
	w.tmuxFrame = make(map[imagePickerNativeRow]terminalimage.TmuxImage)
	w.nativeFrame = make(map[int]imagePickerNativeRow)
	w.nativeReady = make(map[int]bool)
	for i := range 3 {
		row := key
		row.row = i + 5
		text := w.nativeViewRow(row, i)
		require.Equal(t, 36, strings.Count(text, string(kitty.Placeholder)))
		require.Contains(t, text, string([]rune{kitty.Placeholder, kitty.Diacritic(i + 5), kitty.Diacritic(0)}))
		require.NotContains(t, text, "\x1b_G")
	}
	require.Len(t, w.tmuxUploads, 1)
	require.True(t, strings.HasPrefix(w.tmuxUploads[0].png, "\x89PNG"))
	w.painted = make([]string, 3)
	w.retainNativeFrame()
	require.Len(t, w.nativeCache, 1)
	var controls strings.Builder
	w.retireTmuxImages(&controls)
	require.Empty(t, controls.String())
	placement := w.tmuxUploads[0].image
	w.tmuxUploads = nil
	w.tmuxFrame = make(map[imagePickerNativeRow]terminalimage.TmuxImage)
	w.nativeTransient = nil
	w.removeNativeRow(key)
	require.Equal(t, placement.Row(0), w.nativeViewRow(key, 0))
	require.Empty(t, w.tmuxUploads, "moving visible rows should reuse the placement")
	w.tmuxFrame = nil
	w.retireTmuxImages(&controls)
	require.Equal(t, placement.Delete(), controls.String())
	w.fallbackTmuxImages()
	require.Equal(t, "blocks", w.images[0].protocol)
	require.Equal(t, 0, w.inlineResizeIndex(interactiveImageSize{width: m.width, height: m.height}))
	requireNativeCacheBound(t, w)
}

func TestTmuxPreviewFitsPlaceholderTable(t *testing.T) {
	size := interactiveImageSize{120, 400, 1, 2}
	bounds := image.Rect(0, 0, 10, 1000)
	require.Equal(t, 297, imagePickerRegionRows(bounds, 7, size, "tmux"))
	require.Equal(t, 350, imagePickerRegionRows(bounds, 7, size, "iterm"))
}
