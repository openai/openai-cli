//go:build !darwin

package images

import (
	"os"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/muesli/cancelreader"
)

func newInteractiveImageReader(input *os.File) (cancelreader.CancelReader, error) {
	return uv.NewCancelReader(input)
}
