package terminalimage

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/openai/openai-cli/internal/imagefont"
)

// The Kitty placeholder table has 297 distinct row diacritics.
const TmuxMaxRows = 297

// tmux owns the cursor and may coalesce or reorder paints. Send a single
// virtual Kitty image to Ghostty and let tmux handle its cells as text.
type TmuxImage struct {
	ID            uint32
	Columns, Rows int
}

var tmuxSequence atomic.Uint32
var tmuxStart = rand.Uint32N(240 * 127)

func NewTmuxImage(columns, rows int) TmuxImage {
	// tmux 3.5 can quantize RGB even with a truecolor outer terminal.
	// Use a palette index and the third diacritic for the high byte.
	n := (tmuxStart + tmuxSequence.Add(1)) % (240 * 127)
	return TmuxImage{ID: (n/240+1)<<24 | (16 + n%240), Columns: columns, Rows: rows}
}

func (img TmuxImage) Row(y int) string {
	var cells strings.Builder
	fmt.Fprintf(&cells, "\x1b[38;5;%dm", img.ID&255)
	for x := range img.Columns {
		cells.WriteRune(kitty.Placeholder)
		cells.WriteRune(kitty.Diacritic(y))
		cells.WriteRune(kitty.Diacritic(x))
		cells.WriteRune(kitty.Diacritic(int(img.ID >> 24)))
	}
	cells.WriteString("\x1b[0m")
	return cells.String()
}

const tmuxEndChunk = "\x1b_Gq=2,m=0;\x1b\\"

// TmuxFinishUpload closes an upload interrupted by a hidden pane.
func TmuxFinishUpload() string { return ansi.TmuxPassthrough(tmuxEndChunk) }

func (img TmuxImage) Delete() string {
	return ansi.TmuxPassthrough(fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2;\x1b\\", img.ID))
}

func EncodeTmuxImage(ctx context.Context, out io.Writer, img image.Image) error {
	return imagefont.EncodePNG(ctx, &png.Encoder{}, out, img)
}

func (img TmuxImage) Upload(ctx context.Context, out io.Writer, data string, checkPane func()) error {
	return writeTmuxOutput(ctx, out, func(destination io.Writer) error {
		return img.upload(ctx, tmuxWriter{destination}, data, checkPane)
	})
}

func (img TmuxImage) upload(ctx context.Context, w tmuxWriter, data string, checkPane func()) error {
	// Separate transmit and placement so even the first wrapped chunk
	// fits the small atomic tty write budget on macOS.
	options := (&kitty.Options{ID: int(img.ID), Format: kitty.PNG, Quiet: 2}).Options()
	// tmux can silently drop the final chunk when a window becomes
	// hidden. Finish any interrupted transfer before starting a new PNG.
	if _, err := io.WriteString(contextWriter{ctx, w}, tmuxEndChunk); err != nil {
		return err
	}
	if err := writeKittyChunks(ctx, w, data, options, checkPane); err != nil {
		return err
	}
	placement := fmt.Sprintf("\x1b_Ga=p,U=1,i=%d,c=%d,r=%d,q=2;\x1b\\", img.ID, img.Columns, img.Rows)
	_, err := io.WriteString(contextWriter{ctx, w}, placement)
	return err
}

// Wrap only complete graphics commands. The panel and placeholders stay
// outside the passthrough envelope, including their cursor and style controls.
type tmuxWriter struct{ out io.Writer }

func (w tmuxWriter) kittyFrameSize() int {
	if framed, ok := w.out.(interface{ kittyFrameSize() int }); ok {
		// DCS tmux; ST plus a second ESC for each end of the inner APC.
		return framed.kittyFrameSize() - len(ansi.TmuxPassthrough("")) - 2
	}
	return kitty.MaxChunkSize + 128
}

func (w tmuxWriter) Write(data []byte) (int, error) {
	frame := ansi.TmuxPassthrough(string(data))
	n, err := io.WriteString(w.out, frame)
	if n != len(frame) {
		return 0, errors.Join(io.ErrShortWrite, err)
	}
	return len(data), err
}
