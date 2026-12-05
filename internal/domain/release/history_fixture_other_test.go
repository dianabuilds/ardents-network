//go:build !windows

package release

import (
	"errors"
	"os"
)

// Independent fixture setup and flush controls do not borrow the store's
// descriptor-relative implementation when checking persisted results.
func createHistoryFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}
func createHistoryDirectory(path string) error { return os.Mkdir(path, 0700) }
func syncDirectory(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
