package images

import (
	"image"
	"io"
	"os"
	"os/exec"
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
	installProbe := func(t *testing.T, script string) {
		t.Helper()
		// Start each new test executable once before the 250 ms client query.
		// A cold launch on a busy Mac can consume the entire query timeout.
		const header = "#!/bin/sh\nif [ \"$1\" = -V ]; then exit 0; fi\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "tmux"), []byte(header+script), 0700))
		cmd := exec.CommandContext(t.Context(), "tmux", "-V")
		cmd.Env = []string{}
		require.NoError(t, cmd.Run())
	}
	installProbe(t, `
[ "$TMUX" = synthetic ] && [ -z "$OPENAI_API_KEY" ] || exit 1
[ "$1 $2 $3 $4" = "display-message -p -t %17" ] || exit 1
[ "$5" = '#{pane_tty} #{client_termname} #{client_utf8} #{window_active_clients} #{session_attached} #{window_linked} #{pane_in_mode} #{window_zoomed_flag} #{pane_active} #{allow-passthrough}|#{client_pid}/#{client_created}:#{pane_width}x#{pane_height}:#{session_stack}:#{client_discarded}|#{client_written}' ] || exit 1
echo '/dev/null xterm-ghostty 1 1 1 0 0 0 1 on|321/42:120x28:0:0|1024'
`)
	out, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	require.NoError(t, err)
	defer out.Close()
	require.True(t, needsNativeImageOutput(savedImageProtocol("auto", true, os.Getenv)))
	require.False(t, needsNativeImageOutput(savedImageProtocol("off", true, os.Getenv)))
	original := tmuxPreviewState(t.Context(), out)
	require.Equal(t, "321/42", original.client)
	require.NotEmpty(t, original.pane)
	t.Setenv("SSH_TTY", "/dev/pts/5")
	require.Empty(t, tmuxPreviewState(t.Context(), out))
	t.Setenv("SSH_TTY", "")
	t.Run("same-size reattach", func(t *testing.T) {
		_, w := browserForTest(t, 120, 28)
		w.out, w.context = out, t.Context()
		key := imagePickerNativeRow{columns: 4, count: 2, region: imagePickerRegion{rows: 2}}
		entry := recoverySavedImage(t)
		entry.protocol, entry.regionBounds = "tmux", image.Rect(0, 0, 32, 32)
		prepared, err := prepareImageRegion(t.Context(), entry, key)
		require.NoError(t, err)
		entry.columns, entry.nativeRows, entry.rows = key.columns, key.count, prepared.rows
		w.appendImage(entry)
		frame := func() string {
			w.nativeFrame = make(map[int]imagePickerNativeRow)
			w.nativeReady = make(map[int]bool)
			w.tmuxFrame = make(map[imagePickerNativeRow]terminalimage.TmuxImage)
			text := w.nativeViewRow(key, 0)
			var deletes strings.Builder
			w.retireTmuxImages(&deletes)
			require.Empty(t, deletes.String())
			require.True(t, w.writesTmuxImages(text))
			return text
		}
		send := func(text string) {
			require.NoError(t, w.startNativeTransfer(t.Context(), []string{text}, []string{key.identity()}, w.nativeFrame, 5))
		}
		send(frame())
		require.Equal(t, original.client, w.tmuxClient)
		first := w.tmuxImages[key]
		require.NotZero(t, first.ID)
		require.False(t, w.writesTmuxImages("editor only"))
		require.False(t, w.changedTmuxClient(tmuxClientCheck{original.client, tmuxState{}}), "detached")
		require.False(t, w.changedTmuxClient(tmuxClientCheck{original.client, original}))
		cached := frame()
		require.Empty(t, w.tmuxUploads)
		installProbe(t, "echo '/dev/null xterm-ghostty 1 1 1 0 0 0 1 on|987/43:120x28:0:0|1024'")
		send(cached)
		require.Empty(t, w.tmuxImages, "a cached-only frame must recheck its owner")
		require.Empty(t, w.nativePainted)
		require.Zero(t, w.nativeColumn)
		replacement := frame()
		require.Len(t, w.tmuxUploads, 1)
		require.NotEqual(t, first.ID, w.tmuxUploads[0].image.ID)
		require.Equal(t, prepared.rows[0], w.tmuxUploads[0].png)
		send(replacement)
		require.Equal(t, "987/43", w.tmuxClient)
		require.False(t, w.changedTmuxClient(tmuxClientCheck{original.client, original}), "late check")
		require.True(t, w.changedTmuxClient(tmuxClientCheck{w.tmuxClient, original}), "idle reattach")
		require.Empty(t, w.tmuxImages)
		installProbe(t, "echo '/dev/null xterm-ghostty 1 1 1 0 0 0 1 on|321/42:120x28:0:0|2048'")
		send(frame())
		require.Equal(t, original.client, w.tmuxClient)
		watch := w.watchTmuxClient()
		require.NotNil(t, watch)
		require.Nil(t, w.watchTmuxClient(), "one pending probe per gallery")
		w.tmuxWatch()
		require.Nil(t, watch())
		installProbe(t, "echo '/dev/null xterm-ghostty 1 2 2 0 0 0 1 on|321/42:120x28:0:0|2048'")
		shared := tmuxPreviewState(t.Context(), out)
		require.Equal(t, original.client, shared.client)
		require.Empty(t, shared.pane)
		installProbe(t, "echo '/dev/null xterm-256color 1 1 1 0 0 0 1 on|654/44:120x28:0:0|0'")
		other := tmuxPreviewState(t.Context(), out)
		require.True(t, w.changedTmuxClient(tmuxClientCheck{w.tmuxClient, other}))
		require.Empty(t, w.tmuxImages)
		require.Equal(t, "blocks", w.images[0].protocol)
		require.Nil(t, w.watchTmuxClient())
	})
	t.Run("window switch during transfer", func(t *testing.T) {
		installProbe(t, `
if [ -f "$0.second" ]; then
  echo '/dev/null xterm-ghostty 1 1 1 0 0 0 1 on|321/42:120x28:0,1:0|2048'
else
  if [ -f "$0.first" ]; then : > "$0.second"; else : > "$0.first"; fi
  echo '/dev/null xterm-ghostty 1 1 1 0 0 0 1 on|321/42:120x28:0:0|1024'
fi
`)
		shown, err := tryDisplayTmuxImage(t.Context(), out, image.NewRGBA(image.Rect(0, 0, 8, 8)), 4, 8, 16)
		require.NoError(t, err)
		require.FileExists(t, filepath.Join(dir, "tmux.second"))
		require.False(t, shown, "the caller must render color blocks instead of placeholders")
	})
	t.Setenv("PATH", t.TempDir())
	require.Empty(t, tmuxPreviewState(t.Context(), out))
}

func TestTmuxConsecutiveUploadsDetectLostChunks(t *testing.T) {
	sample := func(n uint64) tmuxState { return tmuxState{pane: "visible", written: n} }
	state := sample(0)
	first, second := sample(1<<20), sample(3<<20)
	require.True(t, state.advance(&first, sample(2<<20)))
	require.True(t, state.advance(&second, sample(4<<20)))

	// The same pane can return after a copy-mode or window switch.
	partial := sample(4<<20 + 64<<10)
	require.False(t, state.advance(&partial, sample(5<<20)))
	state = sample(0)
	require.False(t, state.advance(&tmuxState{}, sample(2<<20)))
	state = sample(0)
	require.False(t, state.advance(&first, tmuxState{pane: "resized", written: 2 << 20}))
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
		for _, flags := range []string{"0 1", "0 0", "1 1"} {
			require.True(t, tmuxGhosttyPane(out, "/dev/null xterm-ghostty 1 1 1 0 0 "+flags+" "+value+"\n"))
		}
	}
	for _, reply := range []string{
		"/dev/null xterm-ghostty 1 1 1 0 0 0 1 off",
		"/dev/null xterm-256color 1 1 1 0 0 0 1 on",
		"/dev/null xterm-ghostty 0 1 1 0 0 0 1 on",
		"/dev/null xterm-ghostty 1 0 1 0 0 0 1 on",
		"/dev/null xterm-ghostty 1 2 2 0 0 0 1 on",
		"/dev/null xterm-ghostty 1 1 2 0 0 0 1 all",
		"/dev/null xterm-ghostty 1 1 1 1 0 0 1 all",
		"/dev/null xterm-ghostty 1 1 1 0 1 0 1 on", // Copy mode.
		"/dev/null xterm-ghostty 1 1 1 0 0 1 0 on", // Another pane is zoomed.
		"/dev/null xterm-ghostty 1 1 1 0 0 1 0 all",
		"/dev/zero xterm-ghostty 1 1 1 0 0 0 1 on",
		"/dev/null xterm-ghostty 1 1 1 0 0 0 1",
		"/dev/null xterm-ghostty 1 1 1 0 0 0 1 on\nother",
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
