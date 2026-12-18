package images

import (
	"context"
	"image"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/terminalimage"
)

// Bind the native writer before saving or opening a file. Recheck the
// actual client immediately before sending pixels, after any API wait.
func needsNativeImageOutput(protocol string) bool {
	return protocol == "kitty" || protocol == "iterm-auto" || protocol == "iterm-konsole" ||
		protocol == "blocks" && os.Getenv("TMUX") != "" && os.Getenv("TMUX_PANE") != ""
}

// A static preview remains in terminal history. Studio instead owns and
// deletes its live placements as the user changes images.
func displayTmuxImage(ctx context.Context, out *os.File, img image.Image, columns, cw, ch int) error {
	size := interactiveImageSize{cellWidth: cw, cellHeight: ch}
	rows := imagePickerRegionRows(img.Bounds(), columns, size, "tmux")
	view := terminalimage.NewTmuxImage(columns, rows)
	var data strings.Builder
	if err := terminalimage.EncodeTmuxImage(ctx, &data, img); err != nil {
		return err
	}
	if err := view.Upload(ctx, out, data.String()); err != nil {
		return err
	}
	var text strings.Builder
	for y := range rows {
		text.WriteString(view.Row(y))
		text.WriteByte('\n')
	}
	return terminalimage.WriteControl(ctx, out, text.String())
}

// tmux replaces TERM_PROGRAM. Inherited Ghostty variables can describe a
// previous client, so ask the server about the client displaying this pane.
func tmuxPreview(ctx context.Context, out *os.File) bool {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") ||
		os.Getenv("TMUX") == "" || os.Getenv("STY") != "" || os.Getenv("ZELLIJ") != "" ||
		imageTerminalRemote(os.Getenv) {
		return false
	}
	pane := os.Getenv("TMUX_PANE")
	if len(pane) < 2 || pane[0] != '%' || strings.Trim(pane[1:], "0123456789") != "" {
		return false
	}

	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	const format = "#{pane_tty} #{client_termname} #{client_utf8} #{window_active_clients} #{session_attached} #{window_linked} #{allow-passthrough}"
	cmd := exec.CommandContext(ctx, "tmux", "display-message", "-p", "-t", pane, format)
	cmd.Env = []string{"TMUX=" + os.Getenv("TMUX"), "LC_ALL=C"}
	cmd.WaitDelay = 50 * time.Millisecond
	var reply tmuxReply
	cmd.Stdout = &reply
	if cmd.Run() != nil {
		return false
	}
	return tmuxGhosttyPane(out, string(reply))
}

// A single format line contains only a device name and capability fields.
type tmuxReply []byte

func (r *tmuxReply) Write(data []byte) (int, error) {
	if len(*r)+len(data) > 1024 {
		return 0, io.ErrShortBuffer
	}
	*r = append(*r, data...)
	return len(data), nil
}

func tmuxGhosttyPane(out *os.File, reply string) bool {
	fields := strings.Fields(reply)
	if len(fields) != 7 || !strings.HasPrefix(fields[0], "/dev/") ||
		(fields[1] != "xterm-ghostty" && fields[1] != "ghostty") ||
		fields[2] != "1" || fields[3] != "1" || fields[4] != "1" || fields[5] != "0" ||
		(fields[6] != "on" && fields[6] != "all") {
		return false
	}
	pane, err := os.Stat(fields[0])
	if err != nil {
		return false
	}
	output, err := out.Stat()
	return err == nil && os.SameFile(pane, output)
}

type tmuxUpload struct {
	key   imagePickerNativeRow
	image terminalimage.TmuxImage
	png   string
}

// Keep a placement only while it is visible. Scrolling moves ordinary cells.
// Returning to an evicted image uses the usual verified-file reload path.
func (w *imagePickerWorkspace) tmuxRow(row imagePickerNativeRow, y int) string {
	row.region = imagePickerRegion{rows: row.count}
	w.nativeFrame[y] = row
	key := row.payloadKey()
	img, ok := w.tmuxFrame[key]
	if !ok {
		img, ok = w.tmuxImages[key]
		if !ok {
			png, ready := w.nativePayload(key)
			if !ready {
				return "Preparing preview…"
			}
			img = terminalimage.NewTmuxImage(row.columns, row.count)
			w.tmuxUploads = append(w.tmuxUploads, tmuxUpload{key, img, png})
		}
		w.tmuxFrame[key] = img
	}
	w.nativeReady[y] = true
	return img.Row(row.row)
}

// Commit the new set only after the transfer succeeds. Until then, cleanup
// owns both the previous placements and any partially uploaded replacements.
func (w *imagePickerWorkspace) retireTmuxImages(output *strings.Builder) {
	for key, img := range w.tmuxImages {
		if _, visible := w.tmuxFrame[key]; !visible {
			output.WriteString(img.Delete())
		}
	}
	for _, upload := range w.tmuxUploads {
		w.tmuxImages[upload.key] = upload.image
	}
}

func (w *imagePickerWorkspace) fallbackTmuxImages() {
	for i := range w.images {
		entry := &w.images[i]
		if entry.protocol != "tmux" {
			continue
		}
		w.invalidateRegionImage(i)
		entry.protocol = "blocks"
		// Reuse the verified-file resize worker for visible images.
		entry.unavailableSize = &interactiveImageSize{}
	}
	w.tmuxFrame = nil
}
