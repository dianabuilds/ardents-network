//go:build !windows

package route

import (
	"errors"
	"os"
	"syscall"
)

func validateClosedSpendRootAccess(_ string, info os.FileInfo) error {
	status, ok := info.Sys().(*syscall.Stat_t)
	if !ok || status.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o077 != 0 {
		return errors.New("closed spend root is not owner-private")
	}
	return nil
}

func validateClosedSpendFileAccess(_ *os.File, info os.FileInfo) error {
	status, ok := info.Sys().(*syscall.Stat_t)
	if !ok || status.Uid != uint32(os.Geteuid()) || status.Nlink != 1 || info.Mode().Perm()&0o077 != 0 {
		return errors.New("closed spend file is not owner-private and single-link")
	}
	return nil
}
