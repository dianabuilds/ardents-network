//go:build !windows

package release

import "os"

func durableRename(root *os.Root, oldPath, newPath string) error {
	return root.Rename(oldPath, newPath)
}

func syncDirectory(root *os.Root, path string) error {
	directory, err := root.Open(path)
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
