package terminal

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IsWritableFile checks a known read-only handle without writing to it.
func IsWritableFile(file *os.File) bool {
	const fileAccessInformation = 8
	var status windows.IO_STATUS_BLOCK
	var access uint32
	err := windows.NtQueryInformationFile(windows.Handle(file.Fd()), &status,
		(*byte)(unsafe.Pointer(&access)), uint32(unsafe.Sizeof(access)), fileAccessInformation)
	// Some redirected devices do not support access queries.
	return err != nil || access&(windows.FILE_WRITE_DATA|windows.FILE_APPEND_DATA) != 0
}
