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

// vaultFilesystem owns the original ancestors and the three internal storage
// directories. Identity loss retires this owner through the end of its lifetime.
// Only the original serial operation uses the owner after construction.
type vaultFilesystem struct {
	anchors     []vaultDirectoryAnchor
	directories []vaultDirectory
	lock        os.FileInfo
	operation   *vaultOperationLock
	failure     error
}

type vaultDirectoryAnchor struct {
	path    string
	file    *os.File
	info    os.FileInfo
	private bool
}

type vaultDirectory struct {
	path string
	root *os.Root
}

func openVaultFilesystem(root string) (_ *vaultFilesystem, resultErr error) {
	storage := &vaultFilesystem{}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, storage.close())
		}
	}()
	if err := storage.openAncestors(root); err != nil {
		return nil, err
	}
	for _, path := range []string{root, filepath.Join(root, "records"), filepath.Join(root, "quarantine")} {
		if path != root {
			if err := storage.pin(path, true); err != nil {
				return nil, err
			}
		}
		anchor := &storage.anchors[len(storage.anchors)-1]
		anchor.private = true
		if err := vaultDirectoryAccess(anchor.file, anchor.info, true); err != nil {
			return nil, fmt.Errorf("Vault directory access %q: %w", path, err)
		}
		held, err := os.OpenRoot(path)
		if err != nil {
			return nil, fmt.Errorf("open Vault directory: %w", err)
		}
		storage.directories = append(storage.directories, vaultDirectory{path: path, root: held})
		original, err := held.Stat(".")
		if err != nil || !os.SameFile(anchor.info, original) {
			return nil, fmt.Errorf("Vault directory identity %q: %w", path, errors.Join(ErrInvalid, err))
		}
	}
	if err := storage.check(); err != nil {
		return nil, err
	}
	lock, err := prepareVaultLock(&storage.directories[0])
	if err != nil {
		return nil, err
	}
	storage.lock = lock
	return storage, storage.check()
}

func (storage *vaultFilesystem) openAncestors(path string) error {
	parent := filepath.Dir(path)
	if parent == path {
		return storage.pin(path, false)
	}
	if err := storage.openAncestors(parent); err != nil {
		return err
	}
	return storage.pin(path, true)
}

func (storage *vaultFilesystem) pin(path string, create bool) error {
	before, err := os.Lstat(path)
	if create && errors.Is(err, os.ErrNotExist) {
		if err := createVaultDirectory(path); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("create Vault directory: %w", err)
		}
		before, err = os.Lstat(path)
	}
	if err != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Vault directory name %q: %w", path, errors.Join(ErrInvalid, err))
	}
	held, err := openVaultDirectoryAnchor(path)
	if err != nil {
		return fmt.Errorf("retain Vault directory: %w", err)
	}
	// Existing ancestors can be shared for traversal. The actual Vault root and
	// its subdirectories are marked private below, before any record is opened.
	actual, err := held.Stat()
	if err != nil || !os.SameFile(before, actual) {
		return fmt.Errorf("Vault directory identity %q: %w", path, errors.Join(ErrInvalid, err, held.Close()))
	}
	if err := vaultDirectoryAccess(held, actual, false); err != nil {
		return fmt.Errorf("Vault directory access %q: %w", path, errors.Join(err, held.Close()))
	}
	storage.anchors = append(storage.anchors, vaultDirectoryAnchor{path: path, file: held, info: actual})
	return nil
}

func (storage *vaultFilesystem) check() error {
	if storage.failure != nil {
		return storage.failure
	}
	for _, original := range storage.anchors {
		linked, linkErr := os.Lstat(original.path)
		opened, openErr := original.file.Stat()
		if linkErr != nil || openErr != nil || !os.SameFile(original.info, linked) || !os.SameFile(original.info, opened) ||
			linked.Mode()&os.ModeSymlink != 0 {
			storage.failure = fmt.Errorf("Vault directory identity changed: %w", errors.Join(ErrInvalid, linkErr, openErr))
			return storage.failure
		}
		if err := vaultDirectoryAccess(original.file, opened, original.private); err != nil {
			storage.failure = fmt.Errorf("Vault directory access changed: %w", err)
			return storage.failure
		}
	}
	if storage.operation != nil {
		if err := storage.operation.check(&storage.directories[0], storage.lock); err != nil {
			storage.failure = fmt.Errorf("Vault lock identity or access changed: %w", err)
			return storage.failure
		}
	}
	return nil
}

func (storage *vaultFilesystem) close() error {
	var err error
	for i := len(storage.directories) - 1; i >= 0; i-- {
		err = errors.Join(err, storage.directories[i].root.Close())
	}
	for i := len(storage.anchors) - 1; i >= 0; i-- {
		err = errors.Join(err, storage.anchors[i].file.Close())
	}
	return err
}

func (storage *vaultFilesystem) directory(path string) *vaultDirectory {
	for i := range storage.directories {
		if storage.directories[i].path == path {
			return &storage.directories[i]
		}
	}
	return nil
}

func (directory *vaultDirectory) list() ([]os.DirEntry, error) {
	file, err := directory.root.Open(".")
	if err != nil {
		return nil, err
	}
	entries, readErr := file.ReadDir(-1)
	return entries, errors.Join(readErr, file.Close())
}

func (directory *vaultDirectory) read(name string, maximum uint64) (body []byte, resultErr error) {
	before, err := directory.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, ErrInvalid
	}
	file, err := directory.root.OpenFile(name, vaultReadFlags(), 0)
	if err != nil {
		return nil, fmt.Errorf("open Vault file: %w (%v)", ErrInvalid, err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, file.Close())
		if resultErr != nil {
			clear(body)
			body = nil
		}
	}()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) || vaultRegularAccess(file, opened) != nil {
		return nil, errors.Join(ErrInvalid, err)
	}
	body, err = io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	if err != nil || uint64(len(body)) > maximum {
		clear(body)
		return nil, errors.Join(ErrInvalid, err)
	}
	named, nameErr := directory.root.Lstat(name)
	held, holdErr := file.Stat()
	if nameErr != nil || holdErr != nil || !os.SameFile(opened, named) || !os.SameFile(opened, held) ||
		opened.Size() != held.Size() || int64(len(body)) != held.Size() ||
		!opened.ModTime().Equal(held.ModTime()) || vaultRegularAccess(file, held) != nil {
		clear(body)
		return nil, fmt.Errorf("recheck Vault file: %w (%v)", ErrInvalid, errors.Join(nameErr, holdErr))
	}
	return body, nil
}

func (directory *vaultDirectory) temporary(prefix string) (*os.File, string, error) {
	for range 32 {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, "", err
		}
		name := prefix + hex.EncodeToString(random[:])
		file, err := directory.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if !errors.Is(err, os.ErrExist) {
			return file, name, err
		}
	}
	return nil, "", ErrInvalid
}

func (vault *Vault) readVaultFile(path string, maximum uint64) ([]byte, error) {
	directory := vault.storage.directory(filepath.Dir(path))
	if directory == nil {
		return nil, ErrInvalid
	}
	return directory.read(filepath.Base(path), maximum)
}

func (directory *vaultDirectory) writeAtomic(name string, body []byte) (resultErr error) {
	temporary, temporaryName, err := directory.temporary(".authority-floor-")
	if err != nil {
		return fmt.Errorf("create authority floor temporary: %w", err)
	}
	defer func() {
		if err := directory.root.Remove(temporaryName); err != nil && !os.IsNotExist(err) {
			resultErr = errors.Join(resultErr, err)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		err = errors.Join(err, temporary.Close())
		return fmt.Errorf("protect authority floor temporary: %w", err)
	}
	if _, err := temporary.Write(body); err != nil {
		err = errors.Join(err, temporary.Close())
		return fmt.Errorf("write authority floor: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		err = errors.Join(err, temporary.Close())
		return fmt.Errorf("flush authority floor: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close authority floor: %w", err)
	}
	if err := directory.replace(temporaryName, name); err != nil {
		return fmt.Errorf("publish authority floor: %w", err)
	}
	if err := directory.sync(); err != nil {
		return fmt.Errorf("flush authority floor directory: %w", err)
	}
	return nil
}
