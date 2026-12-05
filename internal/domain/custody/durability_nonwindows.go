//go:build !windows

package custody

import (
	"errors"
	"os"
)

func durableRename(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := directory.Sync()
	closeErr := directory.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func (directory *vaultDirectory) replace(oldName, newName string) error {
	return directory.root.Rename(oldName, newName)
}

func (directory *vaultDirectory) sync() error {
	file, err := directory.root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
