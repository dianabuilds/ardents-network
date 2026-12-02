package launch

import (
	"context"
	"errors"
	"os"
	"runtime"
	"syscall"
)

func observeStartupPlatform(ctx context.Context) error {
	if ctx == nil {
		return ErrInput
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if os.Geteuid() == 0 || runtime.GOARCH != "amd64" {
		return ErrNativeUnavailable
	}
	var filesystem syscall.Statfs_t
	if err := syscall.Statfs("/sys/fs/cgroup", &filesystem); err != nil || filesystem.Type != 0x63677270 {
		return errors.Join(ErrNativeUnavailable, err)
	}
	return ctx.Err()
}
