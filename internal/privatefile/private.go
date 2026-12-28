// Package privatefile enforces native access controls shared by media stores,
// local browser sessions and download staging.
package privatefile

import (
	"errors"
	"os"
)

var errPermissions = errors.New("cannot verify private file permissions")

// Create reserves a new leaf exclusively. Never tighten permissions after
// creation and then write data: another reader could already have a handle.
func Create(root *os.Root, name string) (*os.File, error) {
	file, err := create(root, name)
	if err != nil {
		return nil, err
	}
	return checkCreated(file, name, root.Lstat, root.Remove)
}

// CreatePath preserves write-only directory access for image destinations.
func CreatePath(path string) (*os.File, error) {
	file, err := createPath(path)
	if err != nil {
		return nil, err
	}
	return checkCreated(file, path, os.Lstat, os.Remove)
}

func checkCreated(file *os.File, name string, lstat func(string) (os.FileInfo, error), remove func(string) error) (*os.File, error) {
	if err := Check(file); err != nil {
		// Leave a replacement alone, even on the failure path.
		identity, statErr := file.Stat()
		closeErr := file.Close()
		current, lookupErr := lstat(name)
		if statErr == nil && lookupErr == nil && os.SameFile(identity, current) {
			lookupErr = remove(name)
		}
		return nil, errors.Join(err, statErr, closeErr, lookupErr)
	}
	return file, nil
}

// CheckRoot checks the pinned directory itself, not a fresh lookup by name.
func CheckRoot(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(Check(dir), dir.Close())
}

// TempDir returns the same pinned directory that passed the access check.
func TempDir(parent, prefix string) (string, *os.Root, error) {
	path, err := newDirectory(parent, prefix)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, errPermissions
	}
	root, err := os.OpenRoot(path)
	if err == nil {
		actual, statErr := root.Stat(".")
		if statErr != nil || !os.SameFile(info, actual) {
			err = errors.Join(statErr, errPermissions)
		} else {
			err = CheckRoot(root)
		}
		if err == nil {
			return path, root, nil
		}
		err = errors.Join(err, root.Close())
	}
	if current, lookupErr := os.Lstat(path); lookupErr == nil && os.SameFile(current, info) {
		err = errors.Join(err, os.Remove(path))
	}
	return "", nil, err
}
