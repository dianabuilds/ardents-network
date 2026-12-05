package custody

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"
)

// Vault is the exclusive owner of one encrypted record root.
type Vault struct {
	rootPath   string
	root       vaultDirectory
	records    vaultDirectory
	quarantine vaultDirectory
	now        func() time.Time
	mu         sync.Mutex
	closed     bool
	poisoned   bool
}

// Open creates or reopens an owner-private, non-link encrypted Vault root and
// retains native directory handles for its lifetime. It does not unlock any
// record and does not accept a password.
func Open(config VaultConfig) (*Vault, error) {
	if config.Root == "" {
		return nil, ErrInvalid
	}
	root, err := filepath.Abs(config.Root)
	if err != nil {
		return nil, fmt.Errorf("vault root: %w", err)
	}
	directory, err := openVaultRoot(root)
	if err != nil {
		return nil, err
	}
	vault := &Vault{rootPath: root, root: directory}
	failed := true
	defer func() {
		if failed {
			_ = vault.closeDirectories()
		}
	}()
	if err := prepareVaultLock(vault); err != nil {
		return nil, err
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	records, err := openVaultSubdirectory(&vault.root, vaultRecordsDirectory)
	if err != nil {
		return nil, fmt.Errorf("create record root: %w", err)
	}
	vault.records = records
	quarantine, err := openVaultSubdirectory(&vault.root, vaultQuarantineDirectory)
	if err != nil {
		return nil, fmt.Errorf("create quarantine record root: %w", err)
	}
	vault.quarantine = quarantine
	vault.now = now
	if err := vault.validateFilesystem(); err != nil {
		return nil, err
	}
	failed = false
	return vault, nil
}

// Close rejects future operations. It never leaves a record unlocked because
// every operation derives and discards its key before returning.
func (vault *Vault) Close() error {
	vault.mu.Lock()
	defer vault.mu.Unlock()
	if vault.closed {
		return ErrClosed
	}
	vault.closed = true
	return vault.closeDirectories()
}

func (vault *Vault) closeDirectories() error {
	var errs []error
	for _, directory := range []*vaultDirectory{&vault.quarantine, &vault.records, &vault.root} {
		if directory.root != nil {
			errs = append(errs, directory.root.Close())
			directory.root = nil
		}
	}
	return errors.Join(errs...)
}
