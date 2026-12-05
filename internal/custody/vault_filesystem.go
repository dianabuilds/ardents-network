package custody

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	vaultRecordsDirectory    = "records"
	vaultQuarantineDirectory = "quarantine"
	vaultFloorName           = "authority-floors.json"
)

// vaultDirectory retains a native directory handle and the identity admitted
// for that handle. Vault state is never resolved again from rootPath.
type vaultDirectory struct {
	name     string
	root     *os.Root
	identity os.FileInfo
}

func openVaultRoot(path string) (vaultDirectory, error) {
	if err := validateVaultPath(path, false); err != nil {
		return vaultDirectory{}, fmt.Errorf("vault root ancestors: %w", err)
	}
	created := false
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return vaultDirectory{}, fmt.Errorf("create vault root: %w", err)
		}
		created = true
	} else if err != nil {
		return vaultDirectory{}, fmt.Errorf("inspect vault root: %w", err)
	}
	if err := prepareVaultRootAccess(path, created); err != nil {
		return vaultDirectory{}, fmt.Errorf("protect vault root: %w", err)
	}
	if err := validateVaultPath(path, true); err != nil {
		return vaultDirectory{}, fmt.Errorf("vault root: %w", err)
	}
	pathInfo, err := os.Lstat(path)
	if err != nil || pathInfo.Mode()&os.ModeSymlink != 0 || !pathInfo.IsDir() {
		return vaultDirectory{}, fmt.Errorf("vault root: %w", ErrInvalid)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return vaultDirectory{}, fmt.Errorf("open vault root: %w", err)
	}
	directory := vaultDirectory{name: ".", root: root}
	file, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return vaultDirectory{}, fmt.Errorf("pin vault root: %w", err)
	}
	opened, statErr := file.Stat()
	accessErr := statErr
	if accessErr == nil {
		accessErr = validateVaultPrivateDirectory(file, opened)
	}
	closeErr := file.Close()
	if statErr != nil || accessErr != nil || closeErr != nil || !os.SameFile(pathInfo, opened) {
		_ = root.Close()
		return vaultDirectory{}, fmt.Errorf("pin vault root: %w", ErrInvalid)
	}
	directory.identity = opened
	return directory, nil
}

// validateVaultPath rejects replaceable path components before any retained
// state is trusted. rootRequired is false only before a new root is created.
func validateVaultPath(path string, rootRequired bool) error {
	clean := filepath.Clean(path)
	for current := clean; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if current == clean && rootRequired {
				return ErrInvalid
			}
		} else if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return ErrInvalid
		} else if err := validateVaultPathObject(current, info); err != nil {
			return err
		} else if current == clean {
			if rootRequired {
				if err := validateVaultRootAccess(current, info); err != nil {
					return err
				}
			}
		} else if err := validateVaultAncestorAccess(current, info); err != nil {
			return err
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
	}
	return nil
}

func openVaultSubdirectory(parent *vaultDirectory, name string) (vaultDirectory, error) {
	created := false
	if err := parent.root.Mkdir(name, 0o700); err == nil {
		created = true
	} else if !errors.Is(err, os.ErrExist) {
		return vaultDirectory{}, err
	}
	before, err := parent.root.Lstat(name)
	if err != nil || before.Mode()&os.ModeSymlink != 0 || !before.IsDir() {
		return vaultDirectory{}, ErrInvalid
	}
	file, err := parent.root.Open(name)
	if err != nil {
		return vaultDirectory{}, err
	}
	if created {
		if err := protectVaultPrivateHandle(file, true); err != nil {
			_ = file.Close()
			return vaultDirectory{}, ErrInvalid
		}
	}
	opened, statErr := file.Stat()
	accessErr := statErr
	if accessErr == nil {
		accessErr = validateVaultPrivateDirectory(file, opened)
	}
	closeErr := file.Close()
	if statErr != nil || accessErr != nil || closeErr != nil || !os.SameFile(before, opened) {
		return vaultDirectory{}, ErrInvalid
	}
	root, err := parent.root.OpenRoot(name)
	if err != nil {
		return vaultDirectory{}, err
	}
	pinned, err := root.Stat(".")
	if err != nil || !os.SameFile(opened, pinned) {
		_ = root.Close()
		return vaultDirectory{}, ErrInvalid
	}
	return vaultDirectory{name: name, root: root, identity: opened}, nil
}

func (vault *Vault) validateFilesystem() error {
	if vault.poisoned {
		return ErrInvalid
	}
	if err := validateVaultPath(vault.rootPath, true); err != nil ||
		validateVaultRootIdentity(vault.rootPath, &vault.root) != nil ||
		validateVaultSubdirectory(&vault.root, &vault.records) != nil ||
		validateVaultSubdirectory(&vault.root, &vault.quarantine) != nil {
		vault.poisoned = true
		return ErrInvalid
	}
	return nil
}

func validateVaultRootIdentity(path string, directory *vaultDirectory) error {
	before, err := os.Lstat(path)
	if err != nil || before.Mode()&os.ModeSymlink != 0 || !before.IsDir() || !os.SameFile(before, directory.identity) {
		return ErrInvalid
	}
	opened, err := directory.root.Stat(".")
	if err != nil || !os.SameFile(opened, directory.identity) {
		return ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return ErrInvalid
	}
	actual, statErr := file.Stat()
	accessErr := statErr
	if accessErr == nil {
		accessErr = validateVaultPrivateDirectory(file, actual)
	}
	closeErr := file.Close()
	if statErr != nil || accessErr != nil || closeErr != nil || !os.SameFile(actual, directory.identity) {
		return ErrInvalid
	}
	return nil
}

func validateVaultSubdirectory(parent, directory *vaultDirectory) error {
	before, err := parent.root.Lstat(directory.name)
	if err != nil || before.Mode()&os.ModeSymlink != 0 || !before.IsDir() || !os.SameFile(before, directory.identity) {
		return ErrInvalid
	}
	pinned, err := directory.root.Stat(".")
	if err != nil || !os.SameFile(pinned, directory.identity) {
		return ErrInvalid
	}
	file, err := parent.root.Open(directory.name)
	if err != nil {
		return ErrInvalid
	}
	actual, statErr := file.Stat()
	accessErr := statErr
	if accessErr == nil {
		accessErr = validateVaultPrivateDirectory(file, actual)
	}
	closeErr := file.Close()
	if statErr != nil || accessErr != nil || closeErr != nil || !os.SameFile(actual, directory.identity) {
		return ErrInvalid
	}
	return nil
}

func (vault *Vault) openVaultRegular(directory *vaultDirectory, name string) (*os.File, error) {
	before, err := directory.root.Lstat(name)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			vault.poisoned = true
		}
		return nil, err
	}
	if !before.Mode().IsRegular() {
		vault.poisoned = true
		return nil, ErrInvalid
	}
	file, err := directory.root.Open(name)
	if err != nil {
		vault.poisoned = true
		return nil, err
	}
	opened, statErr := file.Stat()
	after, afterErr := directory.root.Lstat(name)
	accessErr := statErr
	if accessErr == nil {
		accessErr = validateVaultPrivateFile(file, opened)
	}
	if statErr != nil || afterErr != nil || accessErr != nil || !opened.Mode().IsRegular() ||
		!os.SameFile(before, opened) || !os.SameFile(opened, after) {
		_ = file.Close()
		vault.poisoned = true
		return nil, ErrInvalid
	}
	return file, nil
}

func (vault *Vault) readVaultRegular(directory *vaultDirectory, name string, maximum uint64) ([]byte, error) {
	file, err := vault.openVaultRegular(directory, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	if err != nil {
		zero(body)
		return nil, err
	}
	if uint64(len(body)) > maximum {
		zero(body)
		return nil, ErrInvalid
	}
	return body, nil
}

func (vault *Vault) createVaultTemporary(directory *vaultDirectory, prefix string) (*os.File, string, error) {
	for range 100 {
		var random [16]byte
		if _, err := io.ReadFull(rand.Reader, random[:]); err != nil {
			return nil, "", err
		}
		name := prefix + hex.EncodeToString(random[:])
		file, err := directory.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if err := protectVaultPrivateHandle(file, false); err != nil {
			_ = file.Close()
			_ = directory.root.Remove(name)
			return nil, "", ErrInvalid
		}
		info, statErr := file.Stat()
		if statErr != nil || validateVaultPrivateFile(file, info) != nil {
			_ = file.Close()
			_ = directory.root.Remove(name)
			vault.poisoned = true
			return nil, "", ErrInvalid
		}
		return file, name, nil
	}
	return nil, "", ErrInvalid
}

func (vault *Vault) syncVaultDirectory(directory *vaultDirectory) error {
	file, err := directory.root.Open(".")
	if err != nil {
		vault.poisoned = true
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(info, directory.identity) || validateVaultPrivateDirectory(file, info) != nil {
		vault.poisoned = true
		return ErrInvalid
	}
	return syncVaultDirectoryHandle(file)
}

func (vault *Vault) readVaultDirectory(directory *vaultDirectory) ([]os.DirEntry, error) {
	file, err := directory.root.Open(".")
	if err != nil {
		vault.poisoned = true
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(info, directory.identity) || validateVaultPrivateDirectory(file, info) != nil {
		vault.poisoned = true
		return nil, ErrInvalid
	}
	return file.ReadDir(-1)
}

func readExternalRegularFile(path string, maximum uint64) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, statErr := file.Stat()
	after, afterErr := os.Lstat(path)
	if statErr != nil || afterErr != nil || !opened.Mode().IsRegular() ||
		!os.SameFile(before, opened) || !os.SameFile(opened, after) {
		return nil, ErrInvalid
	}
	body, err := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(body)) > maximum {
		zero(body)
		return nil, ErrInvalid
	}
	return body, nil
}
