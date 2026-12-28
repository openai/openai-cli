//go:build windows

// Package windowsfile handles private creation and non-following Windows file opens.
package windowsfile

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Callers translate these setup failures into their own diagnostics.
var (
	ErrInvalidName = errors.New("private file requires a local filename")
	ErrOwner       = errors.New("cannot inspect private file owner")
	ErrPermissions = errors.New("cannot prepare private file permissions")
)

// CreatePrivate creates one leaf in root, without replacing an existing file.
// The protected DACL grants full access to the current user, SYSTEM, and Administrators.
// Set it at creation: later changes cannot revoke access through existing handles.
func CreatePrivate(root *os.Root, name string) (*os.File, error) {
	return createPrivate(root, name, 0, windows.FILE_NON_DIRECTORY_FILE)
}

// CreateTemporary creates a private file that Windows removes when its last handle closes.
func CreateTemporary(root *os.Root, name string) (*os.File, error) {
	return createPrivate(root, name, windows.DELETE, windows.FILE_NON_DIRECTORY_FILE|windows.FILE_DELETE_ON_CLOSE)
}

// CreatePrivateDirectoryAt creates a private directory relative to a pinned parent.
func CreatePrivateDirectoryAt(root *os.Root, name string) (*os.File, error) {
	return createPrivate(root, name, 0, windows.FILE_DIRECTORY_FILE)
}

func createPrivate(root *os.Root, name string, extraAccess, options uint32) (*os.File, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, ErrInvalidName
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	directory, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	return createObject(name, windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(directory.Fd()), ObjectName: objectName,
		Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}, extraAccess, options)
}

var freeUnicodeString = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlFreeUnicodeString")

// CreatePrivateDirectory creates path with a protected, inheritable private DACL.
func CreatePrivateDirectory(path string) (*os.File, error) {
	return createPath(path, windows.FILE_DIRECTORY_FILE)
}

// CreatePrivatePath creates a new file without requiring list access to the parent.
func CreatePrivatePath(path string) (*os.File, error) {
	if !filepath.IsLocal(filepath.Base(path)) {
		return nil, ErrInvalidName
	}
	return createPath(path, windows.FILE_NON_DIRECTORY_FILE)
}

func createPath(path string, options uint32) (*os.File, error) {
	dosName, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	if err := freeUnicodeString.Find(); err != nil {
		return nil, err
	}
	// Let Windows resolve DOS, relative, UNC, and extended paths itself.
	var objectName windows.NTUnicodeString
	if err := windows.RtlDosPathNameToNtPathName(dosName, &objectName, nil, nil); err != nil {
		return nil, err
	}
	defer freeUnicodeString.Call(uintptr(unsafe.Pointer(&objectName)))
	return createObject(path, windows.OBJECT_ATTRIBUTES{
		ObjectName: &objectName, Attributes: windows.OBJ_CASE_INSENSITIVE,
	}, 0, options)
}

func createObject(name string, attributes windows.OBJECT_ATTRIBUTES, extraAccess, options uint32) (*os.File, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, ErrOwner
	}
	op := "open"
	access := uint32(windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE) | extraAccess
	flags := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	grants := "D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FA;;;SY)(A;;FA;;;BA)"
	if options&windows.FILE_DIRECTORY_FILE != 0 {
		op = "mkdir"
		access = windows.FILE_READ_ATTRIBUTES | windows.READ_CONTROL | windows.SYNCHRONIZE
		flags = windows.FILE_ATTRIBUTE_DIRECTORY
		grants = "D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	}
	attributes.SecurityDescriptor, err = windows.SecurityDescriptorFromString(grants)
	if err != nil {
		return nil, ErrPermissions
	}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, access, &attributes, &windows.IO_STATUS_BLOCK{}, nil,
		flags, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_CREATE,
		options|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		if status, ok := err.(windows.NTStatus); ok {
			err = status.Errno()
		}
		return nil, &os.PathError{Op: op, Path: name, Err: err}
	}
	return os.NewFile(uintptr(handle), name), nil
}
