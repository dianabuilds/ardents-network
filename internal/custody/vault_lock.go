package custody

import (
	"errors"
	"fmt"
	"os"
)

const vaultLockName = ".ardents-custody-vault.lock"

func prepareVaultLock(vault *Vault) error {
	file, err := vault.openVaultRegular(&vault.root, vaultLockName)
	if errors.Is(err, os.ErrNotExist) {
		file, createErr := vault.root.root.OpenFile(vaultLockName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if createErr != nil {
			return fmt.Errorf("create custody Vault lock: %w", createErr)
		}
		if err := protectVaultPrivateHandle(file, false); err != nil {
			_ = file.Close()
			_ = vault.root.root.Remove(vaultLockName)
			return ErrInvalid
		}
		info, statErr := file.Stat()
		if statErr != nil || info.Size() != 0 || validateVaultPrivateFile(file, info) != nil {
			_ = file.Close()
			_ = vault.root.root.Remove(vaultLockName)
			vault.poisoned = true
			return ErrInvalid
		}
		if closeErr := file.Close(); closeErr != nil {
			return fmt.Errorf("close custody Vault lock: %w", closeErr)
		}
		return vault.syncVaultDirectory(&vault.root)
	}
	if err != nil {
		return ErrInvalid
	}
	info, statErr := file.Stat()
	closeErr := file.Close()
	if statErr != nil || closeErr != nil || info.Size() != 0 {
		return ErrInvalid
	}
	return nil
}
