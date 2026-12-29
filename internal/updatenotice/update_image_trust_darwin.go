package updatenotice

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const quarantineAttribute = "com.apple.quarantine"

// Keep the incoming package's own quarantine. When the replacement has none,
// carry forward the installed image's exact native attribute. Both descriptors
// identify checked executable bytes. Do not transfer any other metadata.
func preservePreparedImageTrust(current, next *os.File) error {
	if current == nil || next == nil {
		return errCache
	}
	incoming, err := readQuarantine(next)
	if err != nil || incoming != nil {
		return err
	}
	existing, err := readQuarantine(current)
	if err != nil || existing == nil {
		return err
	}
	if err := unix.Fsetxattr(int(next.Fd()), quarantineAttribute, existing, unix.XATTR_CREATE); err != nil {
		return err
	}
	if !preservedQuarantine(current, next) {
		return errCache
	}
	return next.Sync()
}

// A copy can succeed on a filesystem that discards quarantine.
func preservedQuarantine(source, target *os.File) bool {
	existing, err := readQuarantine(source)
	if err != nil {
		return false
	}
	if existing == nil {
		return true
	}
	incoming, err := readQuarantine(target)
	return err == nil && incoming != nil && bytes.Equal(existing, incoming)
}

func readQuarantine(file *os.File) ([]byte, error) {
	size, err := unix.Fgetxattr(int(file.Fd()), quarantineAttribute, nil)
	if errors.Is(err, unix.ENOATTR) || errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if size == 0 || size > 64<<10 {
		return nil, errCache
	}
	data := make([]byte, size)
	n, err := unix.Fgetxattr(int(file.Fd()), quarantineAttribute, data)
	if err != nil || n != size {
		return nil, errCache
	}
	return data, nil
}

// Publish a fresh inode. An outstanding write descriptor on the staged file
// must not survive into the installation, even if its ACL has since changed.
func pinActivationImage(ctx context.Context, root *os.Root, file *os.File, before os.FileInfo, expected string) (*os.File, os.FileInfo, error) {
	next, err := root.OpenFile("next.tmp", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if os.IsExist(err) {
			return nil, nil, errPreparedUpdate
		}
		return nil, nil, err
	}
	defer root.Remove("next.tmp")
	keep := false
	defer func() {
		if !keep {
			next.Close()
		}
	}()
	if !safeCacheMember(next) {
		return nil, nil, errCache
	}
	if _, err := io.Copy(next, contextReader{ctx, io.NewSectionReader(file, 0, before.Size())}); err != nil {
		return nil, nil, err
	}
	if err := next.Chmod(0700); err != nil {
		return nil, nil, err
	}
	if err := preservePreparedImageTrust(file, next); err != nil {
		return nil, nil, err
	}
	if err := next.Sync(); err != nil {
		return nil, nil, err
	}
	digest, err := fileDigest(ctx, next)
	if err != nil || digest != expected {
		return nil, nil, errPreparedUpdate
	}
	info, err := next.Stat()
	if err != nil || !safeOpenedUpdateFile(next) {
		return nil, nil, errCache
	}
	named, err := root.Lstat("next")
	if err != nil || !sameUpdateFile(before, named) || !safeOpenedUpdateFile(file) {
		return nil, nil, errCache
	}
	if err := root.Rename("next.tmp", "next"); err != nil {
		return nil, nil, err
	}
	keep = true
	return next, info, nil
}
