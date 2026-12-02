//go:build !windows

package durablefile

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// OpenLease opens one exclusive root lease file and retains it only after the
// strict identity check: the opened target must be a regular file with exactly
// one link, so a symlink (refused by O_NOFOLLOW), a non-regular
// file or a multiply-linked inode can never become the store's exclusive fence.
// openWrap, when non-empty, wraps an open failure; busyWrap wraps a contended
// flock. The caller keeps ownership of the returned file and its lease lifecycle.
func OpenLease(path string, flags int, openWrap, busyWrap string) (*os.File, error) {
	file, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		if openWrap != "" {
			return nil, fmt.Errorf("%s: %w", openWrap, err)
		}
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	native, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || native.Nlink != 1 {
		return nil, errors.Join(errors.New("invalid history lease identity"), file.Close())
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", busyWrap, err), file.Close())
	}
	return file, nil
}

// ReleaseLease unlocks and closes one retained lease file, joining both results
// so a physical close failure is never hidden behind an unlock failure.
func ReleaseLease(file *os.File) error {
	if file == nil {
		return nil
	}
	return errors.Join(syscall.Flock(int(file.Fd()), syscall.LOCK_UN), file.Close())
}

// AcquireOwnerLease holds a regular, single-link owner lease exclusively.
// The owner chooses existing, create-if-missing or exclusive creation with os flags.
func AcquireOwnerLease(path string, flags int) (*os.File, error) {
	switch flags {
	case os.O_RDWR, os.O_RDWR | os.O_CREATE, os.O_RDWR | os.O_CREATE | os.O_EXCL:
		return OpenLease(path, flags, "", "acquire exclusive root lease")
	default:
		return nil, os.ErrInvalid
	}
}

// LeaseBusy reports only contention on a live owner lease.
func LeaseBusy(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}
