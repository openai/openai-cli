package images

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-cli/internal/terminalimage"
	"github.com/tidwall/gjson"
)

// Progress follows the same explicit font opt-in as the final image. The
// progress renderer reserves gallery space for the final image's placement.
func imageProgressProtocol(mode string, terminal bool, getenv func(string) string) string {
	return savedImageProtocol(mode, terminal, getenv)
}

// A malformed optional preview does not prevent receiving the final image.
// Rendering and output failures propagate, including cancellation, so callers
// never continue writing another image after partially failed terminal output.
func (p *imageOutputPlan) displayImageProgress(ctx context.Context, event gjson.Result, out io.Writer, protocol string) (unavailable bool, err error) {
	return p.displayEncodedProgress(ctx, event.Get("b64_json"), event.Get("partial_image_index").Int(), out, protocol)
}

func (p *imageOutputPlan) displayEncodedProgress(ctx context.Context, encoded gjson.Result, index int64, out io.Writer, protocol string) (unavailable bool, err error) {
	p.stopLoadingFeedback()
	warn := func(message string) (bool, error) {
		if err := ctx.Err(); err != nil {
			return true, err
		}
		// This notice belongs with the terminal progress. Keep stderr clear for
		// a later structured API, saving, or cancellation error.
		return true, readable.WriteText(clioutput.Writer{Context: ctx, Sink: out}, message)
	}
	const unavailableMessage = "Progress preview unavailable; waiting for the final image."
	if encoded.Type != gjson.String || encoded.String() == "" {
		return warn(unavailableMessage)
	}
	img, err := terminalimage.DecodePreview(ctx, base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(encoded.String())))
	if err != nil {
		return warn(unavailableMessage)
	}
	label := fmt.Sprintf("Progress preview %d", index+1)
	if p.partialImages > 0 {
		label += fmt.Sprintf(" of %d", p.partialImages)
	}
	if _, err := fmt.Fprintln(clioutput.Writer{Context: ctx, Sink: out}, label+":"); err != nil {
		return false, err
	}
	// Share the saved-image sizing calculation, but not its recovery messages:
	// the final image has not arrived yet and there is no output file to retry.
	file, ok := out.(*os.File)
	if !ok || !cliterminal.IsWriterTerminal(out) {
		return false, errors.New("inline previews require a terminal")
	}
	width, height, sizeErr := term.GetSize(file.Fd())
	if sizeErr != nil || width < 2 || height < 2 {
		return warn(unavailableMessage)
	}
	cellWidth, cellHeight := terminalimage.CellSize(file.Fd())
	columns := savedImagePreviewColumns(img.Bounds(), width, height, cellWidth, cellHeight)
	if protocol == "font" {
		columns = terminalimage.FontPreviewColumns(img.Bounds(), columns, height)
	}
	if columns < 1 && protocol != "iterm-auto" {
		return warn(unavailableMessage)
	}
	if protocol == "blocks" {
		if shown, err := tryDisplayTmuxImage(ctx, file, img, columns, cellWidth, cellHeight); shown || err != nil {
			return false, err
		}
		if err := readable.WriteText(clioutput.Writer{Context: ctx, Sink: out}, "Inline preview (color approximation):"); err != nil {
			return false, err
		}
	}
	err = terminalimage.WriteProgress(ctx, out, img, protocol, columns)
	if ctx.Err() != nil {
		return false, errors.Join(err, ctx.Err())
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	var fontErr *terminalimage.FontError
	if errors.As(err, &fontErr) {
		// No image characters were written. Rollback failures remain fatal.
		// Do not substitute a pixelated preview for the requested sharp one.
		return warn("Sharp progress preview unavailable; waiting for the final image.")
	}
	if err != nil {
		return false, err
	}
	_, err = fmt.Fprintln(clioutput.Writer{Context: ctx, Sink: out})
	return false, err
}
