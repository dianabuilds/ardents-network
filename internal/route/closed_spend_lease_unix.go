//go:build !windows

package route

import (
	"errors"
	"os"
	"syscall"
)

type closedSpendLease struct{ file *os.File }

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
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return closedSpendLease{}, errors.New("closed spend journal is already owned")
	}
	if _, err := verifyClosedSpendFile(root, closedSpendLockName, file, 0); err != nil {
		return closedSpendLease{}, errors.Join(err, syscall.Flock(int(file.Fd()), syscall.LOCK_UN), file.Close())
	}
	return closedSpendLease{file: file}, nil
}

func (lease closedSpendLease) release() error {
	if lease.file == nil {
		return nil
	}
	return errors.Join(syscall.Flock(int(lease.file.Fd()), syscall.LOCK_UN), lease.file.Close())
}
