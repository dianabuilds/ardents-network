package custody

import (
	"errors"
	"fmt"
	"os"
)

const vaultLockName = ".ardents-custody-vault.lock"

func prepareVaultLock(directory *vaultDirectory) (os.FileInfo, error) {
	if _, err := directory.root.Lstat(vaultLockName); errors.Is(err, os.ErrNotExist) {
		file, err := directory.root.OpenFile(vaultLockName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if err := errors.Join(file.Close(), directory.sync()); err != nil {
				return nil, fmt.Errorf("flush custody Vault lock: %w", err)
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("create custody Vault lock: %w", err)
		}
	} else if err != nil {
		return nil, err
	}
	named, err := directory.root.Lstat(vaultLockName)
	if err != nil || !named.Mode().IsRegular() || named.Size() != 0 {
		return nil, errors.Join(ErrInvalid, err)
	}
	file, err := openVaultLockMetadata(directory)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(named, info) || info.Size() != 0 || vaultRegularAccess(file, info) != nil {
		return nil, errors.Join(ErrInvalid, err, file.Close())
	}
	return info, file.Close()
}
