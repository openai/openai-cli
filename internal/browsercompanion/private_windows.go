//go:build windows

package browsercompanion

import (
	"crypto/rand"
	"os"
	"path/filepath"

	"github.com/openai/openai-cli/internal/windowsfile"
)

func PrivateDirectory(parent, prefix string) (string, error) {
	path := filepath.Join(parent, prefix+rand.Text())
	file, err := windowsfile.CreatePrivateDirectory(path)
	if err != nil {
		return "", err
	}
	if err = file.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}
func privateFile(root *os.Root, name string) (*os.File, error) {
	return windowsfile.CreatePrivate(root, name)
}
