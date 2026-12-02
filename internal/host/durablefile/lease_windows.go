package durablefile

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// AcquireOwnerLease opens a nonsharing regular single-link file. New files
// receive an owner-only DACL before any other process can open them.
func AcquireOwnerLease(path string, flags int) (*os.File, error) {
	var disposition uint32
	switch flags {
	case os.O_RDWR:
		disposition = windows.OPEN_EXISTING
	case os.O_RDWR | os.O_CREATE:
		disposition = windows.OPEN_ALWAYS
	case os.O_RDWR | os.O_CREATE | os.O_EXCL:
		disposition = windows.CREATE_NEW
	default:
		return nil, os.ErrInvalid
	}
	handle, err := openOwnerOnlyLease(path, disposition)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks != 1 {
		return nil, errors.Join(errors.New("invalid history lease identity"), err, windows.CloseHandle(handle))
	}
	return os.NewFile(uintptr(handle), path), nil
}

// ReleaseLease releases exclusive access by closing its retained handle.
func ReleaseLease(file *os.File) error {
	if file == nil {
		return nil
	}
	return file.Close()
}

func LeaseBusy(err error) bool { return errors.Is(err, windows.ERROR_SHARING_VIOLATION) }
