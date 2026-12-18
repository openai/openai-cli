package images

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/imagegallery"
	"github.com/openai/openai-cli/internal/imageoutput"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-cli/internal/terminalimage"
)

var errImagePreviewUnavailable = errors.New("image cannot be displayed in this terminal")

// Separate rendered batch previews without adding space after the final entry.
// A later skipped entry can leave the gap before its existing warning.
func displaySavedImages(ctx context.Context, saved []imageoutput.SavedImage, out io.Writer, display func(imageoutput.SavedImage) (bool, error)) error {
	separator := clioutput.Writer{Context: ctx, Sink: out}
	for i, file := range saved {
		if err := ctx.Err(); err != nil {
			return err
		}
		rendered, err := display(file)
		if err != nil {
			return err
		}
		if rendered && i+1 < len(saved) {
			if _, err := fmt.Fprintln(separator); err != nil {
				return err
			}
		}
	}
	return nil
}

// displaySavedImage previews only bytes from the completed save operation. It
// reports completed rendering and never opens a viewer or changes the saved file.
func displaySavedImage(ctx context.Context, saved imageoutput.SavedImage, out, diagnostics io.Writer, mode string) (bool, error) {
	protocol := savedImageProtocol(mode, cliterminal.IsWriterTerminal(out), os.Getenv)
	if protocol == "" {
		return false, nil
	}
	if diagnostics == nil {
		diagnostics = os.Stderr
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	img, err := terminalimage.ReadSavedMatching(ctx, saved.Path, saved.SHA256)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if errors.Is(err, terminalimage.ErrSavedImageChanged) {
			return false, readable.WriteText(diagnostics, "Inline preview skipped: the saved file changed before it could be displayed. Check the output file.")
		}
		return false, readable.WriteText(diagnostics, "Inline preview unavailable. The image is saved; open the saved file to view it. No need to generate again.")
	}
	err = displayDecodedSavedImage(ctx, img, out, diagnostics, protocol)
	if errors.Is(err, errImagePreviewUnavailable) {
		return false, nil
	}
	return err == nil, err
}

// displayDecodedSavedImage shares geometry, rendering and font recovery with
// local preview, whose caller reports invalid input before reaching this point.
func displayDecodedSavedImage(ctx context.Context, img image.Image, out, diagnostics io.Writer, protocol string) error {
	file, ok := out.(*os.File)
	if !ok || !cliterminal.IsWriterTerminal(out) {
		return errors.New("inline previews require a terminal")
	}
	if diagnostics == nil {
		diagnostics = os.Stderr
	}
	width, height, err := term.GetSize(file.Fd())
	if err != nil || width < 2 || height < 2 {
		return reportImagePreviewUnavailable(diagnostics, "Inline preview unavailable: widen the terminal and retry the saved image.")
	}
	// Fit tall previews as well as wide ones. Native protocols retain all pixels.
	cellWidth, cellHeight := terminalimage.CellSize(file.Fd())
	columns := savedImagePreviewColumns(img.Bounds(), width, height, cellWidth, cellHeight)
	if protocol == "font" {
		columns = terminalimage.FontPreviewColumns(img.Bounds(), columns, height)
	}
	if columns < 1 && protocol != "iterm-auto" {
		return reportImagePreviewUnavailable(diagnostics, "Inline preview unavailable: the image is too tall for this terminal. Open the saved file to view it.")
	}
	if protocol == "blocks" {
		if shown, err := tryDisplayTmuxImage(ctx, file, img, columns, cellWidth, cellHeight); shown || err != nil {
			return err
		}
		if err := readable.WriteText(out, "Inline preview (color approximation):"); err != nil {
			return err
		}
	}
	err = terminalimage.Write(ctx, out, img, protocol, columns)
	if err == nil && protocol == "font" {
		return nil
	}
	var fontErr *terminalimage.FontError
	if errors.As(err, &fontErr) && ctx.Err() == nil {
		// A FontError guarantees no image glyphs were written. A block fallback is
		// safe and does not replace this tab's earlier immutable glyph assignments.
		if writeErr := reportImageFontUnavailable(diagnostics, fontErr); writeErr != nil {
			return writeErr
		}
		if !errors.Is(err, imagegallery.ErrFull) && savedImageBlockColor(os.Getenv) {
			// Font preparation can outlive a window resize. Recheck the current
			// viewport before emitting the optional block fallback.
			width, height, sizeErr := term.GetSize(file.Fd())
			if sizeErr != nil {
				return errImagePreviewUnavailable
			}
			cellWidth, cellHeight := terminalimage.CellSize(file.Fd())
			columns = min(columns, savedImagePreviewColumns(img.Bounds(), width, height, cellWidth, cellHeight))
			if columns < 1 {
				return errImagePreviewUnavailable
			}
			if err := readable.WriteText(out, "Inline preview (color approximation):"); err != nil {
				return err
			}
			err = terminalimage.Write(ctx, out, img, "blocks", columns)
		} else {
			return errImagePreviewUnavailable
		}
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out)
	return err
}

func reportImageFontUnavailable(out io.Writer, err error) error {
	message := err.Error()
	var pathErr *os.PathError
	var linkErr *os.LinkError
	if errors.As(err, &pathErr) || errors.As(err, &linkErr) {
		// Wrapped or joined filesystem errors can expose several cache paths.
		// Keep those details out of diagnostics, including any wrapper text.
		message = "image font files could not be accessed; open the saved file to view it"
	}
	return readable.WriteText(out, fmt.Sprintf("Sharp inline preview unavailable: %s. The image is saved; no need to generate again.", message))
}

func savedImagePreviewColumns(bounds image.Rectangle, width, height, cellWidth, cellHeight int) int {
	if bounds.Empty() || width < 2 || height < 2 || cellWidth < 1 || cellHeight < 1 {
		return 0
	}
	// The renderer preserves image proportions using actual cell geometry when
	// available. Apply the same geometry here so native images fit vertically.
	// Keep exact fits exact. Decoded images and native window fields are bounded;
	// multiplying in int64 also avoids overflowing on 32-bit platforms.
	columns := min(int64(64), int64(width)-1)
	fit := (int64(height) - 2) * int64(cellHeight) * int64(bounds.Dx()) / (int64(cellWidth) * int64(bounds.Dy()))
	return int(min(columns, fit))
}

func savedImageProtocol(mode string, terminal bool, getenv func(string) string) string {
	return savedImageProtocolForOS(mode, terminal, getenv, runtime.GOOS)
}

func imageTerminalMultiplexed(getenv func(string) string) bool {
	term := getenv("TERM")
	return getenv("TMUX") != "" || getenv("STY") != "" || getenv("ZELLIJ") != "" ||
		strings.HasPrefix(term, "screen") || strings.HasPrefix(term, "tmux")
}

func imageTerminalRemote(getenv func(string) string) bool {
	return getenv("SSH_CONNECTION") != "" || getenv("SSH_CLIENT") != "" || getenv("SSH_TTY") != ""
}

func savedImageProtocolForOS(mode string, terminal bool, getenv func(string) string, goos string) string {
	if !terminal || mode == "off" {
		return ""
	}
	ci := strings.ToLower(getenv("CI"))
	t := getenv("TERM")
	if (ci != "" && ci != "0" && ci != "false") || t == "dumb" {
		return ""
	}
	if !imageTerminalMultiplexed(getenv) {
		switch getenv("TERM_PROGRAM") {
		case "kitty", "ghostty":
			return "kitty"
		case "iTerm.app", "WezTerm":
			return "iterm"
		case "WarpTerminal":
			// The CLI host does not identify Warp's platform in WSL or SSH.
			// Preserve the fallback when Windows may own the terminal.
			wsl := getenv("WSL_DISTRO_NAME") != "" || getenv("WSL_INTEROP") != ""
			if wsl || imageTerminalRemote(getenv) {
				break
			}
			// Warp documents native image protocols on macOS and Linux.
			if goos == "darwin" || goos == "linux" {
				return "kitty"
			}
		case "vscode":
			// VS Code does not export whether its optional image renderer is
			// active. This is an explicit user assertion, not autodetection.
			// Never query the terminal or inspect settings from this selector.
			if getenv("OPENAI_VSCODE_IMAGES") == "1" {
				return "iterm-auto"
			}
		case "Apple_Terminal":
			// Kitty can inherit TERM_PROGRAM when launched from Apple Terminal.
			// Require both Kitty markers; nested terminals can inherit its window ID.
			if t == "xterm-kitty" && getenv("KITTY_WINDOW_ID") != "" {
				return "kitty"
			}
			if mode == "on" && !imageTerminalRemote(getenv) && goos == "darwin" {
				return "font"
			}
		case "":
			if t == "xterm-kitty" || t == "xterm-ghostty" {
				return "kitty"
			}
			// The assertion requires Konsole's resize/scroll fix. Its version
			// identifies protocol support only, not whether that fix is present.
			// Other platforms lack the cancellable output worker.
			version := getenv("KONSOLE_VERSION")
			if (goos == "darwin" || goos == "linux") && getenv("OPENAI_KONSOLE_IMAGES") == "1" && len(version) == 6 {
				if number, err := strconv.Atoi(version); err == nil && number >= 220400 {
					return "iterm-konsole"
				}
			}
		}
	}
	if savedImageBlockColor(getenv) {
		return "blocks"
	}
	return ""
}

func savedImageBlockColor(getenv func(string) string) bool {
	if getenv("NO_COLOR") != "" || getenv("FORCE_COLOR") == "0" || getenv("CLICOLOR") == "0" {
		return false
	}
	color := strings.ToLower(getenv("COLORTERM"))
	return strings.Contains(getenv("TERM"), "256color") || color == "truecolor" || color == "24bit" || getenv("TERM_PROGRAM") == "Apple_Terminal"
}

func reportImagePreviewUnavailable(out io.Writer, message string) error {
	if err := readable.WriteText(out, message); err != nil {
		return err
	}
	return errImagePreviewUnavailable
}
