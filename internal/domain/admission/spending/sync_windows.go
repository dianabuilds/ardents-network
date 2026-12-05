//go:build windows

package spending

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

const spendExistingFlags = 0

func spendRootAdmitted(info os.FileInfo) bool { return info.IsDir() }

func openSpendSyncDirectory(root *os.Root) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(root.Name())
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), root.Name()), nil
}

func checkSpendFileLinks(file *os.File) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("closed spend file is indirect or has multiple links")
	}
	return nil
}
