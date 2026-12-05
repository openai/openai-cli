package admin

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/openai/openai-cli/internal/output"
)

var (
	errAdminKeySecretPermissions = errors.New("the operating system cannot verify private access to the secret file")
	errAdminKeySecretChanged     = errors.New("the secret file changed or is no longer available at the requested path")
	errAdminKeySecretCleanup     = errors.New("the CLI could not clean up the reserved file")
)

type adminKeySecretFile struct {
	path        string
	requested   string
	name        string
	root        *os.Root
	parent      *os.File
	file        *os.File
	reservation os.FileInfo
}

func reserveAdminKeySecretFile(path string) (_ *adminKeySecretFile, err error) {
	directory, name := filepath.Split(path)
	if !filepath.IsLocal(name) || name == "." || name == ".." {
		return nil, errors.New("the secret output path must name a new file")
	}
	if directory == "" {
		directory = "."
	}
	// Resolve the parent before cleaning it. A symlink followed by ".."
	// selects the parent of the link target.
	directory, err = filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, err
	}
	directory, err = filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	dest := &adminKeySecretFile{path: filepath.Join(directory, name), requested: path, name: name, root: root}
	defer func() {
		if err != nil {
			if cleanupErr := dest.finish(true); cleanupErr != nil {
				err = errors.Join(err, errAdminKeySecretCleanup, cleanupErr)
			}
		}
	}()
	dest.parent, err = root.Open(".")
	if err != nil {
		return nil, err
	}
	if err := checkAdminKeySecretParent(dest.parent); err != nil {
		return nil, err
	}
	dest.file, err = output.CreatePrivateDownloadFile(root, name)
	if err != nil {
		return nil, err
	}
	dest.reservation, err = dest.file.Stat()
	if err != nil {
		return nil, err
	}
	if _, err := dest.verifyOpenFile(0); err != nil {
		return nil, err
	}
	return dest, nil
}

func (d *adminKeySecretFile) deliver(data []byte) error {
	if _, err := d.verifyOpenFile(0); err != nil {
		return err
	}
	n, writeErr := d.file.Write(data)
	if n != len(data) && writeErr == nil {
		writeErr = io.ErrShortWrite
	}
	syncErr := d.file.Sync()
	info, verifyErr := d.verifyOpenFile(int64(len(data)))
	closeErr := d.closeFile()
	if err := errors.Join(writeErr, syncErr, verifyErr, closeErr); err != nil {
		return err
	}
	return d.verifyPath(info)
}

func (d *adminKeySecretFile) verifyOpenFile(size int64) (os.FileInfo, error) {
	if err := checkAdminKeySecretParent(d.parent); err != nil {
		return nil, err
	}
	info, err := d.file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return nil, errAdminKeySecretChanged
	}
	if err := checkAdminKeySecretFile(d.file, info); err != nil {
		return nil, err
	}
	return info, d.verifyPath(info)
}

func (d *adminKeySecretFile) verifyPath(info os.FileInfo) error {
	// Check the pinned directory and the path the receipt will print.
	pinned, err := d.root.Lstat(d.name)
	if err != nil || !sameAdminKeySecretFile(info, pinned) {
		return errAdminKeySecretChanged
	}
	current, err := os.Lstat(d.path)
	if err != nil || !sameAdminKeySecretFile(info, current) {
		return errAdminKeySecretChanged
	}
	if d.requested != d.path {
		current, err = os.Lstat(d.requested)
		if err != nil || !sameAdminKeySecretFile(info, current) {
			return errAdminKeySecretChanged
		}
	}
	return nil
}

func sameAdminKeySecretFile(expected, current os.FileInfo) bool {
	return current.Mode().IsRegular() && os.SameFile(expected, current) &&
		expected.Mode() == current.Mode() && expected.Size() == current.Size()
}

// finish removes an unchanged, empty reservation only before dispatch.
func (d *adminKeySecretFile) finish(removeEmpty bool) error {
	var removeErr, parentErr error
	if removeEmpty && d.file != nil {
		removeErr = d.removeEmpty()
	}
	fileErr := d.closeFile()
	if d.parent != nil {
		parentErr = d.parent.Close()
		d.parent = nil
	}
	return errors.Join(removeErr, fileErr, parentErr, d.root.Close())
}

func (d *adminKeySecretFile) closeFile() error {
	if d.file == nil {
		return nil
	}
	err := d.file.Close()
	d.file = nil
	return err
}

func (d *adminKeySecretFile) removeEmpty() error {
	owned, err := d.file.Stat()
	if err != nil {
		return err
	}
	// A directory writable by another user can invalidate a path check before
	// unlink. Keep the empty file whenever we cannot check this boundary.
	if err := checkAdminKeySecretParent(d.parent); err != nil {
		return err
	}
	current, err := d.root.Lstat(d.name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || d.reservation == nil || owned.Size() != 0 ||
		!sameAdminKeySecretFile(d.reservation, owned) || !owned.ModTime().Equal(d.reservation.ModTime()) ||
		!sameAdminKeySecretFile(owned, current) || !current.ModTime().Equal(owned.ModTime()) {
		return errAdminKeySecretChanged
	}
	return d.root.Remove(d.name)
}
