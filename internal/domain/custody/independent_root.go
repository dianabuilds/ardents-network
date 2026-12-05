package custody

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
)

var independentRootRecord = []byte("ardents-custody-independent-root-v1\n")

// admitIndependentRoot records fresh development-root birth. Existing records
// or floors cannot obtain signing provenance through a renamed owner. Generic
// encrypted evidence operations do not create this marker or adopt authority.
func (vault *Vault) admitIndependentRoot() error {
	directory := vault.storage.directory(vault.root)
	const name = "independent-root"
	raw, err := directory.read(name, maximumFloorBytes)
	if err == nil {
		if !bytes.Equal(raw, independentRootRecord) {
			return ErrInvalid
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	empty, err := vault.isEmpty()
	if err != nil {
		return err
	}
	if !empty {
		return ErrInvalid
	}
	// Empty record directories alone do not prove an independent root: another
	// owner may already retain state here. Birth admits only the empty native
	// layout Open prepared, never unrelated files, directories or symlinks.
	entries, err := directory.list()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case vaultLockName:
			if !entry.Type().IsRegular() {
				return ErrInvalid
			}
		case "records", "quarantine":
			if !entry.IsDir() {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	if _, err := directory.root.Lstat(filepath.Base(vault.floors)); !errors.Is(err, os.ErrNotExist) {
		return ErrInvalid
	}
	if err := vault.check(); err != nil {
		return err
	}
	file, err := directory.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(independentRootRecord)
	syncErr := file.Sync()
	closeErr := file.Close()
	return errors.Join(writeErr, syncErr, closeErr, directory.sync())
}

func (vault *Vault) requireIndependentRoot() error {
	raw, err := vault.storage.directory(vault.root).read("independent-root", maximumFloorBytes)
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, independentRootRecord) {
		return ErrInvalid
	}
	return nil
}
