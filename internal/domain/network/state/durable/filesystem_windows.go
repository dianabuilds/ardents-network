//go:build windows

package durable

import (
	"fmt"
	"path/filepath"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/durablefile"
)

type rootLease struct{ handle syscall.Handle }

func acquireRootLease(root string) (rootLease, error) {
	return openRootLease(root, syscall.OPEN_ALWAYS)
}

func acquireFreshRootLease(root string) (rootLease, error) {
	return openRootLease(root, syscall.CREATE_NEW)
}

func acquireRetainedRootLease(root string) (rootLease, error) {
	return openRootLease(root, syscall.OPEN_EXISTING)
}

func openRootLease(root string, disposition uint32) (rootLease, error) {
	path, err := syscall.UTF16PtrFromString(filepath.Join(root, rootLockName))
	if err != nil {
		return rootLease{}, fmt.Errorf("encode state-root lease path: %w", err)
	}
	handle, err := syscall.CreateFile(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		disposition, syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return rootLease{}, fmt.Errorf("acquire exclusive state-root lease: %w", err)
	}
	if err := durablefile.CheckLeaseIdentity(handle, "state-root lease is not a regular file"); err != nil {
		return rootLease{}, err
	}
	return rootLease{handle: handle}, nil
}

func (lease rootLease) release() error {
	if err := durablefile.ReleaseLeaseHandle(lease.handle); err != nil {
		return fmt.Errorf("release state-root lease: %w", err)
	}
	return nil
}
