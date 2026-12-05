package admin

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func checkAdminKeySecretParent(parent *os.File) error {
	var flags uint32
	handle := windows.Handle(parent.Fd())
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0); err != nil ||
		flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return errAdminKeySecretPermissions
	}
	return checkAdminKeySecretWindowsACL(handle, true)
}

func checkAdminKeySecretFile(file *os.File, _ os.FileInfo) error {
	var info windows.ByHandleFileInformation
	handle := windows.Handle(file.Fd())
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return errAdminKeySecretPermissions
	}
	return checkAdminKeySecretWindowsACL(handle, false)
}

func checkAdminKeySecretWindowsACL(handle windows.Handle, parent bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return errAdminKeySecretPermissions
	}
	const securityInfo = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	descriptor, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, securityInfo)
	if err != nil || descriptor == nil || !descriptor.IsValid() {
		return errAdminKeySecretPermissions
	}
	owner, _, err := descriptor.Owner()
	if err != nil || !trustedAdminKeySecretSID(owner, user.User.Sid) {
		return errAdminKeySecretPermissions
	}
	control, _, err := descriptor.Control()
	if err != nil || (!parent && control&windows.SE_DACL_PROTECTED == 0) {
		return errAdminKeySecretPermissions
	}
	acl, _, err := descriptor.DACL()
	if err != nil || acl == nil {
		return errAdminKeySecretPermissions
	}
	// FILE_DELETE_CHILD can remove a protected file through its parent.
	const deleteChild = 0x40
	const changeEntries = windows.GENERIC_ALL | windows.GENERIC_WRITE | windows.WRITE_DAC | windows.WRITE_OWNER | deleteChild
	var userRead bool
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil || ace == nil {
			return errAdminKeySecretPermissions
		}
		if parent && (ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0) {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || int(ace.Header.AceSize) < int(unsafe.Sizeof(*ace)) {
			return errAdminKeySecretPermissions
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if (!parent || ace.Mask&changeEntries != 0) && !trustedAdminKeySecretSID(sid, user.User.Sid) {
			return errAdminKeySecretPermissions
		}
		if !parent && sid.Equals(user.User.Sid) && ace.Header.AceFlags&windows.INHERIT_ONLY_ACE == 0 &&
			ace.Mask&windows.FILE_GENERIC_READ == windows.FILE_GENERIC_READ {
			userRead = true
		}
	}
	if !parent && !userRead {
		return errAdminKeySecretPermissions
	}
	return nil
}

func trustedAdminKeySecretSID(sid, user *windows.SID) bool {
	return sid != nil && sid.IsValid() &&
		(sid.Equals(user) || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid))
}
