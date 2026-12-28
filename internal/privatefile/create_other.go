//go:build !windows

package privatefile

import "os"

func create(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
}

// Mkdir creates one private directory. CheckRoot verifies it after opening.
func Mkdir(parent *os.Root, name string) error {
	return parent.Mkdir(name, 0700)
}

// MkdirAll creates the store and any missing parents. CheckRoot verifies
// the final directory on the handle used to access the store.
func MkdirAll(path string) error { return os.MkdirAll(path, 0700) }

func newDirectory(parent, prefix string) (string, error) {
	return os.MkdirTemp(parent, prefix)
}

func createPath(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}
