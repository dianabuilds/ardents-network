//go:build !windows

package custody

import (
	"errors"
	"os"
	"syscall"
)

type vaultOperationLock struct{ file *os.File }

func openVaultLockMetadata(directory *vaultDirectory) (*os.File, error) {
	return directory.root.OpenFile(vaultLockName, vaultReadFlags(), 0)
}

func acquireVaultOperationLock(directory *vaultDirectory, expected os.FileInfo) (*vaultOperationLock, error) {
	file, err := directory.root.OpenFile(vaultLockName, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrInvalid
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrBusy
		}
		return nil, ErrInvalid
	}
	lock := &vaultOperationLock{file: file}
	if err := lock.check(directory, expected); err != nil {
		return nil, errors.Join(err, lock.release())
	}
	return lock, nil
}

func (lock *vaultOperationLock) check(directory *vaultDirectory, expected os.FileInfo) error {
	named, nameErr := directory.root.Lstat(vaultLockName)
	held, holdErr := lock.file.Stat()
	if nameErr != nil || holdErr != nil || !os.SameFile(expected, named) || !os.SameFile(expected, held) ||
		held.Size() != 0 || vaultRegularAccess(lock.file, held) != nil {
		return errors.Join(ErrInvalid, nameErr, holdErr)
	}
	return nil
}

func (lock *vaultOperationLock) release() error {
	if lock == nil || lock.file == nil {
		return nil
	}
	unlockErr := syscall.Flock(int(lock.file.Fd()), syscall.LOCK_UN)
	closeErr := lock.file.Close()
	lock.file = nil
	return errors.Join(unlockErr, closeErr)
}
