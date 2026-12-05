//go:build !windows

package custody

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenRejectsSymlinkedVaultRoot(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "vault")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(VaultConfig{Root: link}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("symlinked Vault root error = %v, want invalid", err)
	}
}

func TestOpenRejectsNonPrivateRootAndWritableAncestor(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(VaultConfig{Root: root}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("group-accessible Vault root error = %v, want invalid", err)
	}

	parent := filepath.Join(t.TempDir(), "replaceable")
	if err := os.Mkdir(parent, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o777); err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(parent, "vault")
	if _, err := Open(VaultConfig{Root: candidate}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("replaceable Vault ancestor error = %v, want invalid", err)
	}
	if _, err := os.Lstat(candidate); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unsafe Vault root was created: %v", err)
	}
}

func TestVaultRejectsRootReplacementAfterPasswordEntry(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	vault, err := Open(VaultConfig{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	state := testAuthorityState()
	password := []byte("root replacement custody password")
	created, err := vault.Execute(t.Context(), Operation{Kind: OperationCreateVaultRecord, Authority: state},
		&sequenceSecrets{values: [][]byte{password, password}})
	if err != nil {
		t.Fatal(err)
	}
	input := &replacingVaultSecret{root: root, value: password}
	_, err = vault.Execute(t.Context(), Operation{Kind: OperationVerifyVaultRecord, RecordID: created.RecordID,
		Expected: state.Binding}, input)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("replaced Vault root operation error = %v, want invalid", err)
	}
	if !input.replaced {
		t.Fatal("test did not replace the Vault path")
	}
}

type replacingVaultSecret struct {
	root     string
	value    []byte
	replaced bool
}

func (input *replacingVaultSecret) ReadSecret(context.Context, SecretPrompt) ([]byte, error) {
	if err := os.Rename(input.root, input.root+"-retained"); err != nil {
		return nil, err
	}
	if err := os.Mkdir(input.root, 0o700); err != nil {
		return nil, err
	}
	input.replaced = true
	return append([]byte(nil), input.value...), nil
}

func (*replacingVaultSecret) Confirm(context.Context, ConfirmationPrompt) (bool, error) {
	return false, errors.New("unexpected confirmation")
}
