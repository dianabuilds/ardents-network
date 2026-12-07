package duty

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

type rootLease struct{ file *os.File }

// The existing lease file also records whether directory changes may still
// need confirmation. An empty or unrecognized record requires a sync.
const (
	directoryDirty = byte(1)
	directoryClean = byte(2)
)

func (lease rootLease) directoryConfirmed() bool {
	var mark [2]byte
	n, err := lease.file.ReadAt(mark[:], 0)
	return err == io.EOF && n == 1 && mark[0] == directoryClean
}

func (lease rootLease) beginDirectoryChange() error {
	if _, err := lease.file.WriteAt([]byte{directoryDirty}, 0); err != nil {
		return err
	}
	// A writer can die after a rename or unlink but before syncing its
	// directory. Preserve the obligation even if no staging name remains.
	return lease.file.Sync()
}

func (lease rootLease) directorySynced() {
	// Losing a clean record can only cause another sync. A later mutation
	// must always publish and sync the dirty record first.
	_, _ = lease.file.WriteAt([]byte{directoryClean}, 0)
}

func acquireRootLeaseMode(root string, create bool) (rootLease, error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE
	}
	return openRootLease(root, flags)
}

func acquireFreshRootLease(root string) (rootLease, error) {
	return openRootLease(root, os.O_RDWR|os.O_CREATE|os.O_EXCL)
}

func openRootLease(root string, flags int) (rootLease, error) {
	file, err := durablefile.AcquireOwnerLease(filepath.Join(root, rootLockName), flags)
	if err != nil {
		return rootLease{}, fmt.Errorf("acquire exclusive local role lease: %w", err)
	}
	return rootLease{file: file}, nil
}

func (lease rootLease) release() error {
	return durablefile.ReleaseLease(lease.file)
}

func rootLeaseBusy(err error) bool {
	return durablefile.LeaseBusy(err)
}
