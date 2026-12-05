//go:build !windows

package spending

import (
	"errors"
	"os"
	"syscall"
)

type closedSpendLease struct {
	file    *os.File
	created bool
}

func lockClosedSpendLease(file *os.File, created bool) (closedSpendLease, error) {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return closedSpendLease{}, errors.Join(errors.New("closed spend journal is already owned"), err, file.Close())
	}
	return closedSpendLease{file: file, created: created}, nil
}

func (lease closedSpendLease) release() error {
	if lease.file == nil {
		return nil
	}
	return errors.Join(syscall.Flock(int(lease.file.Fd()), syscall.LOCK_UN), lease.file.Close())
}
