package custody

import (
	"bytes"
	"context"
	"fmt"
)

func (vault *Vault) purgeRecord(ctx context.Context, operation Operation, secrets SecretInput) (Receipt, error) {
	if ctx == nil || secrets == nil || operation.Transition != nil || operation.Preparation != nil || operation.Reconciliation != nil ||
		!isZeroAuthorityState(operation.Authority) || operation.Path != "" || !validRecordID(operation.RecordID) {
		return Receipt{}, ErrInvalid
	}
	raw, state, location, err := vault.exportableRecord(operation.RecordID)
	if err != nil {
		return Receipt{}, err
	}
	password, err := vault.readPassword(ctx, secrets, SecretPromptVaultUnlock)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(password)
	purpose, plaintext, info, err := openEnvelope(raw, password)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(plaintext)
	if purpose != PurposeVault {
		return Receipt{}, ErrInvalid
	}
	authority, err := decodeAuthorityState(plaintext, PurposeVault)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(authority.RootMaterial)
	if authority.Binding != operation.Expected {
		return Receipt{}, ErrInvalid
	}
	confirmed, err := vault.confirm(ctx, secrets, ConfirmationPromptVaultPurge)
	if err != nil || !confirmed {
		if err != nil {
			return Receipt{}, err
		}
		return Receipt{}, ErrInvalid
	}
	current, err := vault.readVaultRegular(location.directory, location.name, maximumEnvelopeBytes)
	if err != nil || !bytes.Equal(current, raw) {
		zero(current)
		return Receipt{}, fmt.Errorf("purge vault record: %w", ErrInvalid)
	}
	zero(current)
	if err := location.directory.root.Remove(location.name); err != nil {
		return Receipt{}, fmt.Errorf("purge vault record: %w", err)
	}
	if err := vault.syncVaultDirectory(location.directory); err != nil {
		return Receipt{}, fmt.Errorf("purge vault record: %w", err)
	}
	return Receipt{Operation: OperationPurgeVaultRecord, RecordID: operation.RecordID, Envelope: info,
		Authority: authorityReceipt(authority), State: state}, nil
}
