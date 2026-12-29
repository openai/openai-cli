package updatenotice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func trustedSystemVerifier(path string) bool {
	file, err := openSystemVerifier(path)
	if err != nil {
		return false
	}
	file.Close()
	return true
}

// Discovery does not authorize a later exec. Pin one checked descriptor for
// both capability probes and attestation, including unenrolled archive setup.
func (d *releaseDelivery) pinVerifier(ctx context.Context, work string) error {
	file, err := openSystemVerifier(d.verifier)
	if err != nil {
		return err
	}
	defer file.Close()
	if d.verifierSnapshot != nil {
		info, err := file.Stat()
		if err != nil || !sameUpdateFile(d.verifierSnapshot, info) {
			return errCache
		}
		return nil
	}
	return d.snapshotVerifier(ctx, file, work)
}

// Check each directory on the route, including symlink targets before any
// ".." components. A protected link to a versioned installation is common.
func openSystemVerifier(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errCache
	}
	parent, err := os.OpenRoot("/")
	if err != nil {
		return nil, err
	}
	defer func() { parent.Close() }()
	parts := strings.Split(path, "/")
	links := 0
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			next, err := openProtectedPath(filepath.Dir(parent.Name()))
			if err != nil {
				return nil, err
			}
			parent.Close()
			parent = next
			continue
		}
		entry, err := parent.Lstat(part)
		if err != nil || !trustedVerifierOwner(entry) {
			return nil, errCache
		}
		switch {
		case entry.Mode()&os.ModeSymlink != 0:
			links++
			if links > 40 {
				return nil, errCache
			}
			target, err := parent.Readlink(part)
			if err != nil {
				return nil, err
			}
			if filepath.IsAbs(target) {
				root, err := os.OpenRoot("/")
				if err != nil {
					return nil, err
				}
				parent.Close()
				parent = root
			}
			parts = append(strings.Split(target, "/"), parts...)
		case entry.IsDir():
			next, err := openVerifierDirectory(parent, part, false)
			if err != nil {
				return nil, err
			}
			parent.Close()
			parent = next
		case entry.Mode().IsRegular() && len(parts) == 0:
			file, err := parent.OpenFile(part, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				return nil, err
			}
			actual, err := file.Stat()
			selected, lookupErr := os.Stat(path)
			if err != nil || lookupErr != nil || !os.SameFile(actual, entry) || !os.SameFile(actual, selected) || !safeVerifierExecutable(file, actual) {
				file.Close()
				return nil, errCache
			}
			return file, nil
		default:
			return nil, errCache
		}
	}
	return nil, errCache
}
