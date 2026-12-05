//go:build windows

package custody

import (
	"errors"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// The portable Windows lane runs these against a real runner temp directory,
// whose path may carry 8.3 short-name components. The lock must bind the exact
// expected file without refusing a legitimate root over path-form differences.
func TestVaultOperationLockAcquiresRunnerTempRoot(t *testing.T) {
	root := testVaultPath(t)
	storage, err := openVaultFilesystem(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.close() })
	lock, err := acquireVaultOperationLock(storage.directory(root), storage.lock)
	if err != nil {
		t.Fatalf("acquire vault operation lock: %v", err)
	}
	if err := lock.release(); err != nil {
		t.Fatal(err)
	}
}

func TestVaultOperationLockRefusesConcurrentHolder(t *testing.T) {
	root := testVaultPath(t)
	storage, err := openVaultFilesystem(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.close() })
	lock, err := acquireVaultOperationLock(storage.directory(root), storage.lock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.release() }()
	if _, err := acquireVaultOperationLock(storage.directory(root), storage.lock); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent acquire = %v, want ErrBusy", err)
	}
}

func TestVaultOpensWhileOriginalOperationLeaseIsHeld(t *testing.T) {
	root := testVaultPath(t)
	first, err := Open(VaultConfig{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	lease, err := acquireVaultOperationLock(first.storage.directory(first.root), first.storage.lock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.release() }()

	second, err := Open(VaultConfig{Root: root})
	if err != nil {
		t.Fatalf("open Vault while the operation lease is held: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if _, err := second.Execute(t.Context(), Operation{}, &sequenceSecrets{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent operation = %v, want ErrBusy", err)
	}
}

func TestVaultDirectoryAnchorsDenyDeleteAccessUntilClose(t *testing.T) {
	parent := t.TempDir()
	vault, err := Open(VaultConfig{Root: filepath.Join(parent, "vault")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })

	paths := []string{parent, vault.root, vault.records, vault.quarantine}
	openForDelete := func(path string) error {
		t.Helper()
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		handle, err := windows.CreateFile(name, windows.DELETE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			return err
		}
		return windows.CloseHandle(handle)
	}
	for _, path := range paths {
		if err := openForDelete(path); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatalf("open retained directory %q with delete access = %v", path, err)
		}
	}
	if err := vault.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if err := openForDelete(path); err != nil {
			t.Fatalf("open joined directory %q with delete access: %v", path, err)
		}
	}
}

func TestVaultWindowsDACLResolvesLocalOwnerAlias(t *testing.T) {
	descriptor, err := windows.SecurityDescriptorFromString("O:LAD:(A;;GA;;;LA)(A;;0x4;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := validateVaultWindowsACL("D:(A;;GA;;;LA)(A;;0x4;;;BU)", acl, owner, false); err != nil {
		t.Fatalf("refused the existing owner and sibling creation rights: %v", err)
	}
}

func TestVaultWindowsAncestorDACLRefusesForeignReplacementRights(t *testing.T) {
	descriptor, err := windows.SecurityDescriptorFromString("O:LAD:(A;;GA;;;LA)(A;;0x40;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := validateVaultWindowsACL("D:(A;;GA;;;LA)(A;;0x40;;;BU)", acl, owner, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("foreign replacement rights = %v, want ErrInvalid", err)
	}
}

func TestVaultLockNamesPathAcceptsShortAndLongForms(t *testing.T) {
	root := testVaultPath(t)
	storage, err := openVaultFilesystem(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.close() })
	lock, err := acquireVaultOperationLock(storage.directory(root), storage.lock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.release() }()
	path := filepath.Join(root, vaultLockName)
	if !vaultLockNamesPath(lock.handle, path) {
		t.Fatal("lock path check refused the long form of its own path")
	}
	encoded, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, 512)
	count, err := windows.GetShortPathName(encoded, &buffer[0], uint32(len(buffer)))
	if err != nil || count == 0 || count >= uint32(len(buffer)) {
		t.Fatal("short-path form unavailable:", err)
	}
	short := windows.UTF16ToString(buffer[:count])
	if !vaultLockNamesPath(lock.handle, short) {
		t.Fatalf("lock path check refused the 8.3 short form %q of its own path", short)
	}
}
