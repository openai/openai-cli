package updatenotice

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/openai/openai-cli/internal/darwinacl"
	"golang.org/x/sys/unix"
)

func safeCacheMember(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode().IsRegular() && ownedUpdatePath(info) && darwinacl.Check(file, darwinacl.ReadOnly) == nil
}

func (cache *noticeCache) safeDirectory() bool {
	dir, err := cache.root.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || !os.SameFile(info, cache.directoryIdentity) || !ownedUpdatePath(info) || darwinacl.Check(dir, darwinacl.ReadOnly) != nil {
		return false
	}
	// Only the managed update tree can supply an executable. Notice caches
	// can live elsewhere, including beneath a symlinked user cache directory.
	if filepath.Base(cache.directory) != ".update" {
		return true
	}
	trusted, err := openProtectedPath(cache.directory)
	if err != nil {
		return false
	}
	defer trusted.Close()
	named, err := trusted.Stat(".")
	return err == nil && os.SameFile(info, named)
}

// Bind the authenticated release, installed image and extracted bytes to the
// private bin directory, independently of the replaceable .update records.
// One fixed-size attribute is replaced atomically on each new preparation.
const preparationAttribute = "com.openai.cli.prepared-update-v1"

func (i *updateInstallation) preparationDirectory() (*os.File, error) {
	dir, err := i.root.Open(".")
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat()
	if err != nil || !os.SameFile(i.directory, info) || !ownedUpdatePath(info) || darwinacl.Check(dir, darwinacl.ReadOnly) != nil {
		dir.Close()
		return nil, errCache
	}
	return dir, nil
}

func (i *updateInstallation) recordPreparation(pending *preparedUpdate) error {
	dir, err := i.preparationDirectory()
	if err != nil {
		return err
	}
	defer dir.Close()
	data, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	return unix.Fsetxattr(int(dir.Fd()), preparationAttribute, digest[:], 0)
}

func (i *updateInstallation) matchesPreparation(pending *preparedUpdate) bool {
	dir, err := i.preparationDirectory()
	if err != nil {
		return false
	}
	defer dir.Close()
	var digest [sha256.Size]byte
	n, err := unix.Fgetxattr(int(dir.Fd()), preparationAttribute, digest[:])
	if err != nil || n != len(digest) {
		return false
	}
	data, err := json.Marshal(pending)
	return err == nil && digest == sha256.Sum256(data)
}
