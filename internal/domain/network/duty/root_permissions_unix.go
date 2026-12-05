//go:build !windows

package duty

import (
	"errors"
	"os"
)

func validateOwnerOnlyRoot(_ string, info os.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("local role root permits group or other access")
	}
	return nil
}

func validateRetainedRootPermissions(root string) error { return validateRootPermissions(root) }

func retainedRecordMode(mode os.FileMode) bool { return mode.IsRegular() && mode.Perm() == 0600 }
