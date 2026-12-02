package output

import (
	"os"

	"golang.org/x/sys/unix"
)

// GNU stat identifies WSL 1's wslfs with this filesystem type.
const wslfsMagic = 0x53464846

func canLinkDownload(source *os.File) bool {
	// On wslfs a caller observed a missing file after a successful save.
	// Keep the destination and staging file on separate inodes there.
	var info unix.Statfs_t
	return unix.Fstatfs(int(source.Fd()), &info) != nil || info.Type != wslfsMagic
}
