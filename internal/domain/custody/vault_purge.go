package custody

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
)

func (vault *Vault) purgeRecord(ctx context.Context, operation Operation, secrets SecretInput) (Receipt, error) {
	if ctx == nil || secrets == nil || !isZeroAuthorityState(operation.authority) || operation.Path != "" || !validRecordID(operation.RecordID) {
		return Receipt{}, ErrInvalid
	}
	raw, state, path, err := vault.readRetainedRecord(operation.RecordID)
	if err != nil {
		return Receipt{}, err
	}
	password, err := readPassword(ctx, secrets, SecretPromptVaultUnlock)
	if err != nil {
		return Receipt{}, err
	}
	defer clear(password)
	purpose, plaintext, info, err := openEnvelope(raw, password)
	if err != nil {
		return Receipt{}, err
	}
	defer clear(plaintext)
	if purpose != PurposeVault {
		return Receipt{}, ErrInvalid
	}
	authority, err := decodeAuthorityState(plaintext, PurposeVault)
	if err != nil {
		return Receipt{}, err
	}
	defer func() {
		clear(authority.RootMaterial)
		clear(authority.AdmissionJournal)
		clear(authority.ServiceJournal)
	}()
	if authority.Binding != operation.Expected {
		return Receipt{}, ErrInvalid
	}
	if authority.Binding.Kind == AuthorityAdmission && state == RecordActive {
		clear(authority.RootMaterial)
		clear(authority.AdmissionJournal)
		clear(authority.ServiceJournal)
		authority, info, err = vault.openCurrentAdmissionAuthority(operation.RecordID, password, operation.Expected)
		if err != nil {
			return Receipt{}, err
		}
	}
	confirmed, err := secrets.Confirm(ctx, ConfirmationPromptVaultPurge)
	if err != nil || !confirmed {
		if err != nil {
			return Receipt{}, err
		}
		return Receipt{}, ErrInvalid
	}
	if err := vault.check(); err != nil {
		return Receipt{}, err
	}
	directory := vault.storage.directory(filepath.Dir(path))
	name := filepath.Base(path)
	retained, err := directory.read(name, maximumEnvelopeBytes)
	if err != nil || !bytes.Equal(raw, retained) {
		clear(retained)
		return Receipt{}, fmt.Errorf("purge vault record: %w", ErrInvalid)
	}
	clear(retained)
	if authority.Binding.Kind == AuthorityAdmission && state == RecordActive {
		ledger, err := admissionLedgerPath(vault.root, operation.RecordID)
		if err != nil {
			return Receipt{}, err
		}
		root := vault.storage.directory(vault.root)
		if err := root.root.Remove(filepath.Base(ledger)); err != nil && !os.IsNotExist(err) {
			return Receipt{}, fmt.Errorf("purge admission ledger: %w", err)
		}
		if err := root.sync(); err != nil {
			return Receipt{}, fmt.Errorf("flush purged admission ledger: %w", err)
		}
	}
	if err := directory.root.Remove(name); err != nil {
		return Receipt{}, fmt.Errorf("purge vault record: %w", err)
	}
	if err := directory.sync(); err != nil {
		return Receipt{}, fmt.Errorf("purge vault record: %w", err)
	}
	return Receipt{Operation: OperationPurgeVaultRecord, RecordID: operation.RecordID, Envelope: info,
		Authority: authorityReceipt(authority), State: state}, nil
}
