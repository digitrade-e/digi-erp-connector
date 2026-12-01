//go:build windows

package dataacl

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CreatePrivateDir creates the folder dir — its parent must exist — with PrivateDirSDDL from its first moment:
// CreateDirectory takes that descriptor, so there is no window in which the folder carries its parent's entries
// (on a default Windows Server every user may create files in a folder an administrator makes under C:\). A dir that
// exists is refused with an error wrapping os.ErrExist, never adopted: someone else made it, with their own entries.
// The new folder is then opened by handle without following it and must be a folder, not a reparse point; the caller
// judges where it resolves (FinalDirPath).
func CreatePrivateDir(dir string) error {
	enableRestorePrivileges() // the owner Administrators, whichever account runs it (SYSTEM over the link)
	sd, err := windows.SecurityDescriptorFromString(PrivateDirSDDL)
	if err != nil {
		return fmt.Errorf("dataacl: the private folder's descriptor: %w", err)
	}
	p, err := windows.UTF16PtrFromString(longPath(dir))
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := windows.CreateDirectory(p, &sa); err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
			return &os.PathError{Op: "mkdir", Path: dir, Err: os.ErrExist}
		}
		return fmt.Errorf("dataacl: create %s: %w", dir, err)
	}
	n, err := open(dir, windows.READ_CONTROL)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(n.h)
	if !n.dir() {
		return fmt.Errorf("dataacl: %s is not a folder after it was created", dir)
	}
	return nil
}
