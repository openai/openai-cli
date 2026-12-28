package privatefile

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/openai/openai-cli/internal/windowsfile"
	"golang.org/x/sys/windows"
)

func createPath(path string) (*os.File, error) {
	return windowsfile.CreatePrivatePath(path)
}

func create(root *os.Root, name string) (*os.File, error) {
	return windowsfile.CreatePrivate(root, name)
}

// Mkdir sets a protected DACL at creation, including on nested store directories.
func Mkdir(parent *os.Root, name string) error {
	dir, err := windowsfile.CreatePrivateDirectoryAt(parent, name)
	if err != nil {
		return err
	}
	return dir.Close()
}

var queryVolumeInformation = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryVolumeInformationFile")

// Ask only for FileFsAttributeInformation, which SMB supports. Query the
// same handle as the security descriptor, even for mapped drives and DFS.
func hasPersistentACLs(handle windows.Handle) bool {
	if queryVolumeInformation.Find() != nil {
		return false
	}
	const fileFsAttributeInformation = 5
	// FILE_FS_ATTRIBUTE_INFORMATION has a variable-length UTF-16 name.
	var info struct {
		attributes, maxComponentLength, nameLength uint32
		name                                       [256]uint16
	}
	var io windows.IO_STATUS_BLOCK
	status, _, _ := queryVolumeInformation.Call(uintptr(handle), uintptr(unsafe.Pointer(&io)),
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), fileFsAttributeInformation)
	return windows.NTStatus(status) == windows.STATUS_SUCCESS && io.Information >= unsafe.Offsetof(info.name) &&
		info.attributes&windows.FILE_PERSISTENT_ACLS != 0
}

// Check accepts an existing private store even if its trusted grants were
// inherited. New objects always get a protected DACL at creation.
func Check(file *os.File) error {
	defer runtime.KeepAlive(file)
	handle := windows.Handle(file.Fd())
	if !hasPersistentACLs(handle) {
		return errPermissions
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return errPermissions
	}
	trusted := func(sid *windows.SID) bool {
		return sid != nil && sid.IsValid() && (sid.Equals(user.User.Sid) ||
			sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid))
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil || !sd.IsValid() {
		return errPermissions
	}
	owner, _, err := sd.Owner()
	if err != nil || !trusted(owner) {
		return errPermissions
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return errPermissions
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil || ace == nil {
			return errPermissions
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || int(ace.Header.AceSize) < int(unsafe.Sizeof(*ace)) ||
			!trusted((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
			return errPermissions
		}
	}
	return nil
}

// MkdirAll protects the store itself, even under a redirected shared cache.
// Existing stores are inspected by CheckRoot, never rewritten.
func MkdirAll(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	dir, err := windowsfile.CreatePrivateDirectory(path)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return dir.Close()
}

func newDirectory(parent, prefix string) (string, error) {
	if parent == "" {
		parent = os.TempDir()
	}
	path := filepath.Join(parent, prefix+rand.Text())
	dir, err := windowsfile.CreatePrivateDirectory(path)
	if err != nil {
		return "", err
	}
	if err := dir.Close(); err != nil {
		return "", errors.Join(err, os.Remove(path))
	}
	return path, nil
}
