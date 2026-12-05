//go:build windows

package custody

import (
	"path/filepath"
	"testing"
)

func TestWindowsAncestorDACLRejectsReplaceableParent(t *testing.T) {
	if err := validateWindowsAncestorDACL("D:(A;;0x001f01ff;;;S-1-5-21-1-2-3-1001)"); err == nil {
		t.Fatal("writable untrusted ancestor DACL was accepted")
	}
	if err := validateWindowsAncestorDACL("D:(A;;0x1200a9;;;S-1-5-21-1-2-3-1001)"); err != nil {
		t.Fatalf("read-only untrusted ancestor DACL error = %v", err)
	}
}

func TestOpenCreatesProtectedWindowsVaultRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	vault, err := Open(VaultConfig{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.validateFilesystem(); err != nil {
		t.Fatalf("new protected Vault root validation: %v", err)
	}
	if err := vault.Close(); err != nil {
		t.Fatal(err)
	}
}
