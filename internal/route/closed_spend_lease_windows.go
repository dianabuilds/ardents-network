//go:build windows

package route

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

type closedSpendLease struct {
	file       *os.File
	overlapped windows.Overlapped
}

func acquireClosedSpendLease(root *os.Root) (closedSpendLease, error) {
	file, created, err := openClosedSpendFile(root, closedSpendLockName, os.O_RDWR, true)
	if err != nil {
		return closedSpendLease{}, err
	}
	if created {
		if err := syncClosedSpendDirectory(root); err != nil {
			return closedSpendLease{}, errors.Join(err, file.Close())
		}
	}
	lease := closedSpendLease{file: file}
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &lease.overlapped); err != nil {
		_ = file.Close()
		return closedSpendLease{}, errors.New("closed spend journal is already owned")
	}
	if _, err := verifyClosedSpendFile(root, closedSpendLockName, file, 0); err != nil {
		return closedSpendLease{}, errors.Join(err, windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &lease.overlapped), file.Close())
	}
	return lease, nil
}

func (lease closedSpendLease) release() error {
	if lease.file == nil {
		return nil
	}
	return errors.Join(windows.UnlockFileEx(windows.Handle(lease.file.Fd()), 0, 1, 0, &lease.overlapped), lease.file.Close())
}
