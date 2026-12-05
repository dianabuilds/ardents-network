package custody

import (
	"errors"
	"fmt"
	"os"
)

const vaultLockName = ".ardents-custody-vault.lock"

func prepareVaultLock(directory *vaultDirectory) (os.FileInfo, error) {
	file, err := openVaultLockMetadata(directory)
	if errors.Is(err, os.ErrNotExist) {
		created, createErr := directory.root.OpenFile(vaultLockName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if createErr == nil {
			if err := errors.Join(created.Close(), directory.sync()); err != nil {
				return nil, fmt.Errorf("flush custody Vault lock: %w", err)
			}
		} else if !errors.Is(createErr, os.ErrExist) {
			return nil, fmt.Errorf("create custody Vault lock: %w", createErr)
		}
		file, err = openVaultLockMetadata(directory)
	}
	if err != nil {
		return nil, fmt.Errorf("open custody Vault lock metadata: %w", errors.Join(ErrInvalid, err))
	}
	info, err := file.Stat()
	if err != nil || info.Size() != 0 {
		return nil, errors.Join(ErrInvalid, err, file.Close())
	}
	if err := vaultRegularAccess(file, info); err != nil {
		return nil, fmt.Errorf("verify custody Vault lock metadata: %w", errors.Join(err, file.Close()))
	}
	return info, file.Close()
}
