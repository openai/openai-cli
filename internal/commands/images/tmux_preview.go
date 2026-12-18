package images

import (
	"context"
	"image"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi/kitty"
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
func tryDisplayTmuxImage(ctx context.Context, out *os.File, img image.Image, columns, cw, ch int) (bool, error) {
	before := tmuxPreviewState(ctx, out)
	if before.pane == "" {
		return false, ctx.Err()
	}
	size := interactiveImageSize{cellWidth: cw, cellHeight: ch}
	rows := imagePickerRegionRows(img.Bounds(), columns, size, "tmux")
	view := terminalimage.NewTmuxImage(columns, rows)
	var data strings.Builder
	if err := terminalimage.EncodeTmuxImage(ctx, &data, img); err != nil {
		return false, err
	}
	current := tmuxPreviewState(ctx, out)
	if current.pane != before.pane {
		return false, ctx.Err()
	}
	visible, err := current.upload(ctx, out, view, data.String())
	if err != nil {
		return false, err
	}
	// tmux may drop chunks while the user switches windows. Keep the
	// color fallback in history instead of cells for a missing image.
	if !visible {
		return false, terminalimage.WriteControl(ctx, out, terminalimage.TmuxFinishUpload()+view.Delete())
	}
	var text strings.Builder
	for y := range rows {
		text.WriteString(view.Row(y))
		text.WriteByte('\n')
	}
	return true, terminalimage.WriteControl(ctx, out, text.String())
}

// A quick switch to copy mode can drop chunks even if the pane becomes
// visible again. Finish the graphics command before falling back to text.
func (state *tmuxState) upload(ctx context.Context, out *os.File, view terminalimage.TmuxImage, png string) (bool, error) {
	var middle *tmuxState
	err := view.Upload(ctx, out, png, func() {
		sample := tmuxPreviewState(ctx, out)
		middle = &sample
	})
	if err != nil {
		return false, err
	}
	return state.advance(middle, tmuxPreviewState(ctx, out)), ctx.Err()
}

type tmuxState struct {
	pane    string
	client  string
	written uint64
}

func (state *tmuxState) advance(middle *tmuxState, after tmuxState) bool {
	before := *state
	if before.pane == "" || before.pane != after.pane || after.written < before.written {
		return false
	}
	// Each visible image starts where the previous upload finished.
	*state = after
	if middle == nil {
		return true
	}
	if middle.pane != before.pane || middle.written < before.written || middle.written > after.written {
		return false
	}
	// tmux can lose part of the PNG and restore the same pane between
	// checks. Compare equal halves without assuming a fixed number of
	// terminal control bytes per frame. This is a loss heuristic, not an
	// acknowledgement. The tolerance covers queued writes and redraws.
	first, second := middle.written-before.written, after.written-middle.written
	const redrawAllowance = 256 << 10
	return max(first, second)-min(first, second) <= redrawAllowance
}

// tmux replaces TERM_PROGRAM. Inherited Ghostty variables can describe a
// previous client, so ask the server about the client displaying this pane.
// Compare the client, geometry and recent window order across an upload.
// A pane can disappear and return before the final chunk is written.
func tmuxPreviewState(ctx context.Context, out *os.File) tmuxState {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") ||
		os.Getenv("TMUX") == "" || os.Getenv("STY") != "" || os.Getenv("ZELLIJ") != "" ||
		imageTerminalRemote(os.Getenv) {
		return tmuxState{}
	}
	pane := os.Getenv("TMUX_PANE")
	if len(pane) < 2 || pane[0] != '%' || strings.Trim(pane[1:], "0123456789") != "" {
		return tmuxState{}
	}

	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	const format = "#{pane_tty} #{client_termname} #{client_utf8} #{window_active_clients} #{session_attached} #{window_linked} " +
		"#{pane_in_mode} #{window_zoomed_flag} #{pane_active} #{allow-passthrough}|" +
		"#{client_pid}/#{client_created}:#{pane_width}x#{pane_height}:#{session_stack}:#{client_discarded}|#{client_written}"
	cmd := exec.CommandContext(ctx, "tmux", "display-message", "-p", "-t", pane, format)
	cmd.Env = []string{"TMUX=" + os.Getenv("TMUX"), "LC_ALL=C"}
	cmd.WaitDelay = 50 * time.Millisecond
	var reply tmuxReply
	cmd.Stdout = &reply
	if cmd.Run() != nil {
		return tmuxState{}
	}
	state, count, ok := strings.Cut(strings.TrimSpace(string(reply)), "|")
	if !ok {
		return tmuxState{}
	}
	identity, written, ok := strings.Cut(count, "|")
	client, _, _ := strings.Cut(identity, ":")
	pid, _, _ := strings.Cut(client, "/")
	if !ok || pid == "" || strings.Trim(pid, "0123456789") != "" {
		return tmuxState{}
	}
	// Wait through detachment, hidden panes and copy mode. A visible but
	// incompatible client (including a shared session) needs color blocks.
	fields := strings.Fields(state)
	if len(fields) != 10 || fields[3] == "0" || fields[4] == "0" || fields[6] != "0" ||
		fields[7] == "1" && fields[8] == "0" {
		return tmuxState{}
	}
	if !tmuxGhosttyPane(out, state) {
		return tmuxState{client: client}
	}
	n, err := strconv.ParseUint(written, 10, 64)
	if err != nil {
		return tmuxState{}
	}
	return tmuxState{pane: state + "|" + identity, client: client, written: n}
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
	if len(fields) != 10 || !strings.HasPrefix(fields[0], "/dev/") ||
		(fields[1] != "xterm-ghostty" && fields[1] != "ghostty") ||
		fields[2] != "1" || fields[3] != "1" || fields[4] != "1" || fields[5] != "0" ||
		fields[6] != "0" || (fields[9] != "on" && fields[9] != "all") {
		return false
	}
	// A visible window may still hide this pane behind a zoomed sibling.
	zoomed, active := fields[7], fields[8]
	if (zoomed != "0" && zoomed != "1") || (active != "0" && active != "1") || (zoomed == "1" && active == "0") {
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

// tmux keeps the pane's text across a detach. The terminal that received
// the PNG owns the image IDs, even when the next client has the same size.
func (w *imagePickerWorkspace) forgetTmuxClient() {
	clear(w.tmuxImages)
	w.tmuxClient, w.tmuxFrame, w.tmuxInterrupted = "", nil, false
	w.nativePainted, w.nativeColumn = nil, 0
}

// Only frames that send graphics, cached cells or deletions need a client
// check in the transfer worker. Editing the prompt does not start a process.
func (w *imagePickerWorkspace) writesTmuxImages(frame string) bool {
	return len(w.tmuxUploads) > 0 || len(w.tmuxImages) > 0 &&
		(len(w.tmuxImages) != len(w.tmuxFrame) || strings.ContainsRune(frame, kitty.Placeholder))
}

type tmuxClientCheck struct {
	owner string
	state tmuxState
}

// A same-size reattach sends no resize event. Keep at most one asynchronous
// check outstanding while the gallery has visible placements.
func (w *imagePickerWorkspace) watchTmuxClient() tea.Cmd {
	if w.context == nil || w.tmuxWatch != nil || w.tmuxClient == "" || len(w.tmuxImages) == 0 || w.nativeTransfer != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(w.context)
	w.tmuxWatch = cancel
	owner, out := w.tmuxClient, w.out
	return func() tea.Msg {
		defer cancel()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(1500 * time.Millisecond):
			return tmuxClientCheck{owner, tmuxPreviewState(ctx, out)}
		}
	}
}

func (w *imagePickerWorkspace) changedTmuxClient(check tmuxClientCheck) bool {
	w.tmuxWatch = nil
	if w.nativeTransfer != nil || check.owner != w.tmuxClient || check.state.client == "" {
		return false
	}
	if check.state.client == check.owner && check.state.pane != "" {
		return false
	}
	w.forgetTmuxClient()
	if check.state.pane == "" {
		w.fallbackTmuxImages()
	}
	return true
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
