//go:build windows

package durablefile

import (
	"errors"
	"syscall"
)

// CheckLeaseIdentity verifies that one opened lease handle names a regular file
// with exactly one link and no reparse point, so a substituted directory or
// link can never become a store's exclusive fence. On refusal it closes the
// handle and joins the caller's exact prose with the inspection and close
// results. A retained handle stays owned by the caller.
func CheckLeaseIdentity(handle syscall.Handle, refusal string) error {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(handle, &info); err != nil ||
		info.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|syscall.FILE_ATTRIBUTE_DIRECTORY) != 0 ||
		info.NumberOfLinks != 1 {
		return errors.Join(errors.New(refusal), err, syscall.CloseHandle(handle))
	}
	return nil
}

// ReleaseLeaseHandle closes one retained lease handle. A zero or invalid handle
// is already released and returns nil.
func ReleaseLeaseHandle(handle syscall.Handle) error {
	if handle == 0 || handle == syscall.InvalidHandle {
		return nil
	}
	return syscall.CloseHandle(handle)
}
