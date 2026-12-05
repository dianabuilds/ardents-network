package release

import (
	"errors"
	"fmt"
	"os"
)

const floorStoreLeaseContents = "ardents-release-decision-exclusive-lease-v1\n"

func acquireFloorStoreLease(root *os.Root) (*os.File, error) {
	lock, err := root.OpenFile(floorStoreLockName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, errors.New("release: state root already has an active or unrecovered lease")
		}
		return nil, fmt.Errorf("release: acquire state-root lease: %w", err)
	}
	if _, err := lock.WriteString(floorStoreLeaseContents); err != nil {
		return nil, abandonFloorStoreLease(root, lock, fmt.Errorf("release: write state-root lease: %w", err))
	}
	if err := lock.Sync(); err != nil {
		return nil, abandonFloorStoreLease(root, lock, fmt.Errorf("release: sync state-root lease: %w", err))
	}
	return lock, nil
}

func abandonFloorStoreLease(root *os.Root, lock *os.File, cause error) error {
	closeErr := lock.Close()
	removeErr := root.Remove(floorStoreLockName)
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(cause, closeErr, removeErr)
}

func (store *floorStore) releaseLease() error {
	if store.root == nil {
		return nil
	}
	leaseErr := store.retainedLeaseIdentity()
	var closeErr error
	if store.lock != nil {
		closeErr = store.lock.Close()
	}
	store.lock = nil
	var removeErr, syncErr error
	if leaseErr == nil {
		removeErr = store.root.Remove(floorStoreLockName)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		if removeErr == nil {
			syncErr = syncDirectory(store.root, ".")
		}
	}
	rootCloseErr := store.root.Close()
	store.root = nil
	return errors.Join(leaseErr, closeErr, removeErr, syncErr, rootCloseErr)
}
