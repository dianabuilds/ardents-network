//go:build !windows

package spending

import (
	"errors"
	"os"
	"syscall"
)

const spendExistingFlags = syscall.O_NONBLOCK

func spendRootAdmitted(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0o022 == 0
}

func openSpendSyncDirectory(root *os.Root) (*os.File, error) { return root.Open(".") }

func checkSpendFileLinks(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || info.Mode().Perm()&0o022 != 0 {
		return errors.New("closed spend file requires one link and private writes")
	}
	return nil
}
