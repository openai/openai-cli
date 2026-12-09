//go:build !windows

package browsercompanion

import "os"

func PrivateDirectory(parent, prefix string) (string, error) { return os.MkdirTemp(parent, prefix) }
func privateFile(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}
