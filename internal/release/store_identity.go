package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// CheckIdentity verifies that every operation still belongs to the retained
// root and exclusive lease acquired by openFloorStore. A mismatch permanently
// retires this store; callers cannot continue through a replacement pathname.
func (store *floorStore) CheckIdentity() error {
	return store.available()
}

func (store *floorStore) checkHistoryIdentity() error {
	if store.failure != nil {
		return store.failure
	}
	if store.root == nil || store.lock == nil {
		return store.retireIdentity(errors.New("retained state root or lease is unavailable"))
	}
	retained, retainedErr := store.root.Stat(".")
	named, namedErr := os.Lstat(store.path)
	if retainedErr != nil || namedErr != nil || !retained.IsDir() || !named.IsDir() || !os.SameFile(retained, named) {
		return store.retireIdentity(errors.Join(errors.New("named state root no longer identifies the retained directory"), retainedErr, namedErr))
	}
	if err := store.retainedLeaseIdentity(); err != nil {
		return store.retireIdentity(err)
	}
	retainedLease, retainedLeaseErr := store.lock.Stat()
	namedLease, namedLeaseErr := os.Lstat(filepath.Join(store.path, floorStoreLockName))
	if retainedLeaseErr != nil || namedLeaseErr != nil || !namedLease.Mode().IsRegular() ||
		namedLease.Mode()&os.ModeSymlink != 0 || !os.SameFile(retainedLease, namedLease) {
		return store.retireIdentity(errors.Join(errors.New("named state-root lease no longer identifies the retained lease"), retainedLeaseErr, namedLeaseErr))
	}
	return nil
}

func (store *floorStore) retainedLeaseIdentity() error {
	if store.root == nil || store.lock == nil {
		return errors.New("release: retained state-root lease is unavailable")
	}
	entry, entryErr := store.root.Lstat(floorStoreLockName)
	opened, openedErr := store.lock.Stat()
	if entryErr != nil || openedErr != nil || !entry.Mode().IsRegular() || entry.Mode()&os.ModeSymlink != 0 ||
		!opened.Mode().IsRegular() || !os.SameFile(entry, opened) {
		return errors.Join(errors.New("release: retained state-root lease changed"), entryErr, openedErr)
	}
	return nil
}

func (store *floorStore) retireIdentity(cause error) error {
	if store.failure == nil {
		store.failure = fmt.Errorf("release: state-root identity changed: %w", cause)
	}
	return store.failure
}
