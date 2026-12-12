package custody

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

func (vault *Vault) delegateAdmissionSigner(ctx context.Context, operation Operation, secrets SecretInput) (Receipt, error) {
	if !validAdmissionIssuance(operation) {
		return Receipt{}, ErrInvalid
	}
	scope, err := admission.DecodePermissionSignerScope(operation.AdmissionRequest)
	if err != nil || scope.Network != operation.Expected.Network ||
		sha256.Sum256(scope.Signer[:]) == operation.Expected.IDCommitment {
		return Receipt{}, ErrInvalid
	}
	if err := vault.requireIndependentRoot(); err != nil {
		return Receipt{}, err
	}
	password, err := readPassword(ctx, secrets, SecretPromptVaultUnlock)
	if err != nil {
		return Receipt{}, err
	}
	defer clear(password)
	source, _, err := vault.openCurrentAdmissionAuthority(operation.RecordID, password, operation.Expected)
	if err != nil {
		return Receipt{}, err
	}
	defer clear(source.RootMaterial)
	defer clear(source.AdmissionJournal)
	if err := vault.check(); err != nil {
		return Receipt{}, err
	}
	key := ed25519.PrivateKey(source.RootMaterial)
	certificate, err := admission.DelegatePermissionSigner(scope, key)
	if err != nil {
		return Receipt{}, err
	}
	// The public half of the unlocked record was checked against Expected.
	// Verify the actual certificate before exporting it; an inconsistent
	// private seed/public-key pair must not produce a successful receipt.
	if err := scope.VerifyDelegation(certificate, key.Public().(ed25519.PublicKey)); err != nil {
		return Receipt{}, ErrInvalid
	}
	return Receipt{Operation: OperationDelegateAdmissionSigner, RecordID: operation.RecordID,
		Authority: authorityReceipt(source), AdmissionDelegation: certificate, State: RecordActive}, nil
}
