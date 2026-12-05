//go:build windows

package release

import "os"

func durableRename(root *os.Root, oldPath, newPath string) error {
	return root.Rename(oldPath, newPath)
}

// Windows has no directory-fsync operation. Every file is flushed before its
// descriptor-relative rename within the retained state root.
func syncDirectory(*os.Root, string) error { return nil }
