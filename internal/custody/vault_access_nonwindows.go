//go:build !windows

package custody

import (
	"os"
	"syscall"
)

func prepareVaultRootAccess(path string, created bool) error {
	if created {
		return os.Chmod(path, 0o700)
	}
	return nil
}

func protectVaultPrivateHandle(file *os.File, directory bool) error {
	if directory {
		return file.Chmod(0o700)
	}
	return file.Chmod(0o600)
}

func validateVaultPathObject(string, os.FileInfo) error { return nil }

func validateVaultRootAccess(_ string, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm() != 0o700 {
		return ErrInvalid
	}
	return nil
}

func validateVaultAncestorAccess(_ string, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != 0 && stat.Uid != uint32(os.Geteuid())) {
		return ErrInvalid
	}
	if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
		return ErrInvalid
	}
	return nil
}

func validateVaultPrivateDirectory(_ *os.File, info os.FileInfo) error {
	return validateVaultRootAccess("", info)
}

func validateVaultPrivateFile(_ *os.File, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm() != 0o600 {
		return ErrInvalid
	}
	return nil
}
