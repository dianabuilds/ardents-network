//go:build !windows

package custody

import (
	"errors"
	"os"
	"testing"
)

func TestVaultRefusesPublicRootBeforeCreatingStorage(t *testing.T) {
	path := testVaultPath(t)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	vault, err := Open(VaultConfig{Root: path})
	if vault != nil {
		_ = vault.Close()
	}
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("public Vault root refusal = %v", err)
	}
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		t.Fatalf("refused Vault root contains storage: %v / %v", entries, err)
	}
}
