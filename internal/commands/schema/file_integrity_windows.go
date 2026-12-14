package schema

import (
	"os"

	"golang.org/x/sys/windows"
)

// Compare the protected owner and DACL set by CreatePrivateDownloadFile.
// Windows mode bits alone cannot detect a new grant to another principal.
func fileProtection(file *os.File) string {
	handle := windows.Handle(file.Fd())
	var flags uint32
	if windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0) != nil ||
		flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return ""
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(handle, &info) != nil || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_READONLY) != 0 {
		return ""
	}
	const securityInfo = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	descriptor, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, securityInfo)
	if err != nil || descriptor == nil || !descriptor.IsValid() {
		return ""
	}
	control, _, err := descriptor.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return ""
	}
	if acl, _, err := descriptor.DACL(); err != nil || acl == nil {
		return ""
	}
	return descriptor.String()
}
