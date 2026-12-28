//go:build windows

package output

import (
	"errors"
	"os"

	"github.com/openai/openai-cli/internal/privatefile"
	"github.com/openai/openai-cli/internal/windowsfile"
)

// CreatePrivateDownloadFile exclusively creates private download staging inside root.
func CreatePrivateDownloadFile(root *os.Root, name string) (*os.File, error) {
	file, err := privatefile.Create(root, name)
	switch {
	case errors.Is(err, windowsfile.ErrInvalidName):
		return nil, errors.New("download staging requires a local filename")
	case errors.Is(err, windowsfile.ErrOwner):
		return nil, errors.New("cannot inspect download file owner")
	case errors.Is(err, windowsfile.ErrPermissions):
		return nil, errors.New("cannot prepare download file permissions")
	}
	return file, err
}

// OpenDownloadDestination opens an existing output without following its final
// reparse point or modifying its contents. nonblock applies only to Unix FIFOs.
func OpenDownloadDestination(path string, nonblock bool) (*os.File, error) {
	return windowsfile.OpenNoFollow(path)
}
