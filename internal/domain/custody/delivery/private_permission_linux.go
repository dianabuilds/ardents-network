package delivery

import (
	"os"
	"path/filepath"
	"syscall"
)

func checkPrivatePermissionDestination(path string, beforeVault bool) error {
	if beforeVault {
		return probePrivatePermission(filepath.Dir(path))
	}
	return nil
}

func privatePermissionMetadata(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func checkPrivatePermissionAccess(_ *os.File, info os.FileInfo) error {
	if !privatePermissionMetadata(info) {
		return ErrPrivatePermissionUnavailable
	}
	return nil
}
