//go:build !windows

package custody

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func normalizeVaultRoot(path string) string {
	if runtime.GOOS != "darwin" {
		return path
	}
	// macOS exposes these system directories as standard root-owned aliases.
	// The resolved /private path is still opened and validated componentwise.
	for _, name := range []string{"/var", "/tmp", "/etc"} {
		if !strings.HasPrefix(path, name+"/") {
			continue
		}
		info, err := os.Lstat(name)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return path
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		target, err := os.Readlink(name)
		if ok && stat.Uid == 0 && err == nil && filepath.Join("/", target) == "/private"+name {
			return "/private" + path
		}
	}
	return path
}

func createVaultDirectory(path string) error { return os.Mkdir(path, 0o700) }

func openVaultDirectoryAnchor(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
}

func vaultDirectoryAccess(_ *os.File, info os.FileInfo, private bool) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return ErrInvalid
	}
	owner := uint32(os.Geteuid())
	if private {
		if stat.Uid != owner || info.Mode() != os.ModeDir|0o700 {
			return ErrInvalid
		}
		return nil
	}
	if stat.Uid != owner && stat.Uid != 0 || info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
		return ErrInvalid
	}
	return nil
}

func vaultReadFlags() int { return os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK }

func vaultRegularAccess(_ *os.File, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || info.Mode() != 0o600 {
		return ErrInvalid
	}
	return nil
}
