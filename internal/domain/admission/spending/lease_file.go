package spending

import (
	"errors"
	"io"
	"os"
)

// The retained lease file distinguishes an opened root from a fresh one.
// Its absence cannot authorize replacing part of an existing spend history.
func openClosedSpendLeaseFile(root *os.Root, retained bool) (*os.File, bool, error) {
	file, err := openSpendRegular(root, closedSpendLockName)
	if err == nil {
		info, statErr := file.Stat()
		if statErr != nil || info.Size() != 0 {
			return nil, false, errors.Join(errors.New("closed spend lease is not empty"), statErr, file.Close())
		}
		return file, false, nil
	}
	if retained || !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	directory, err := root.Open(".")
	if err != nil {
		return nil, false, err
	}
	entries, readErr := directory.Readdirnames(1)
	closeErr := directory.Close()
	if len(entries) != 0 {
		return nil, false, errors.Join(errors.New("closed spend root is missing its retained lease"), closeErr)
	}
	if !errors.Is(readErr, io.EOF) || closeErr != nil {
		return nil, false, errors.Join(readErr, closeErr)
	}
	file, err = root.OpenFile(closedSpendLockName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	return file, err == nil, err
}
