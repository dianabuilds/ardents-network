package custody

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dianabuilds/ardents-network/internal/naming/namespace/authority"
)

// Execute performs exactly one bounded custody operation. It never retains a
// password, derived key, plaintext root, or signing capability after return.
func (vault *Vault) Execute(ctx context.Context, operation Operation, secrets SecretInput) (receipt Receipt, resultErr error) {
	vault.mu.Lock()
	defer vault.mu.Unlock()
	if vault.closed {
		return Receipt{}, ErrClosed
	}
	if err := vault.validateFilesystem(); err != nil {
		return Receipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	operationLock, err := acquireVaultOperationLock(vault)
	if err != nil {
		return Receipt{}, err
	}
	defer func() {
		if err := vault.validateFilesystem(); err != nil {
			receipt = Receipt{}
			resultErr = errors.Join(resultErr, err)
		}
		resultErr = errors.Join(resultErr, operationLock.release())
	}()
	if err := vault.validateFilesystem(); err != nil {
		return Receipt{}, err
	}
	if operation.Kind != OperationIssueServiceCredential && operation.Kind != OperationIssueAdmissionPermission &&
		(len(operation.ServiceRequest) != 0 || operation.ServiceRequestCommitment != ([32]byte{})) {
		return Receipt{}, ErrInvalid
	}
	if operation.Kind != OperationIssueAdmissionPermission &&
		(len(operation.AdmissionRequest) != 0 || operation.AdmissionRequestCommitment != ([32]byte{})) {
		return Receipt{}, ErrInvalid
	}
	switch operation.Kind {
	case OperationCreateVaultRecord:
		if operation.Authority.Binding.Kind == AuthorityAdmission {
			return Receipt{}, ErrInvalid
		}
		return vault.createRecord(ctx, operation, secrets)
	case OperationCreateServiceAuthority:
		return vault.createServiceAuthority(ctx, operation, secrets)
	case OperationCreateAdmissionAuthority:
		return vault.createAdmissionAuthority(ctx, operation, secrets)
	case OperationIssueServiceCredential:
		return vault.issueServiceCredential(ctx, operation, secrets)
	case OperationIssueAdmissionPermission:
		return vault.issueAdmissionPermission(ctx, operation, secrets)
	case OperationVerifyVaultRecord:
		return vault.verifyRecord(ctx, operation, secrets)
	case OperationExportRecoveryBundle:
		return vault.exportBundle(ctx, operation, secrets)
	case OperationRestoreRecoveryBundle:
		return vault.restoreBundle(ctx, operation, secrets)
	case OperationSignNamespaceTransition:
		return vault.signNamespaceTransition(ctx, operation, secrets)
	case OperationPrepareNamespaceSubmission:
		return vault.prepareNamespaceSubmission(ctx, operation, secrets)
	case OperationActivateRecoveredAuthority:
		return vault.activateRecoveredAuthority(ctx, operation, secrets)
	case OperationPurgeVaultRecord:
		return vault.purgeRecord(ctx, operation, secrets)
	default:
		return Receipt{}, ErrInvalid
	}
}

func (vault *Vault) createRecord(ctx context.Context, operation Operation, secrets SecretInput) (Receipt, error) {
	if secrets == nil || operation.RecordID != "" || operation.Path != "" || operation.Expected != (AuthorityBinding{}) || operation.Transition != nil || operation.Preparation != nil || operation.Reconciliation != nil {
		return Receipt{}, ErrInvalid
	}
	if err := vault.prepareFloor(operation.Authority); err != nil {
		return Receipt{}, err
	}
	password, err := vault.readPassword(ctx, secrets, SecretPromptVaultCreate)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(password)
	confirmation, err := vault.readPassword(ctx, secrets, SecretPromptVaultCreateConfirm)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(confirmation)
	if subtle.ConstantTimeCompare(password, confirmation) != 1 {
		return Receipt{}, ErrInvalid
	}
	plaintext, err := encodeAuthorityState(PurposeVault, operation.Authority)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(plaintext)
	envelopeBytes, err := sealEnvelope(PurposeVault, plaintext, password)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(envelopeBytes)
	recordID, err := freshRecordID()
	if err != nil {
		return Receipt{}, err
	}
	if err := vault.writeRecord(recordID, envelopeBytes); err != nil {
		return Receipt{}, err
	}
	if err := vault.advanceFloor(operation.Authority); err != nil {
		return Receipt{}, err
	}
	info, err := inspectEnvelope(envelopeBytes)
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Operation: OperationCreateVaultRecord, RecordID: recordID, Envelope: info, Authority: authorityReceipt(operation.Authority), State: RecordActive}, nil
}

func (vault *Vault) verifyRecord(ctx context.Context, operation Operation, secrets SecretInput) (Receipt, error) {
	if secrets == nil || operation.Path != "" || operation.Transition != nil || operation.Preparation != nil || operation.Reconciliation != nil || !isZeroAuthorityState(operation.Authority) || !validRecordID(operation.RecordID) {
		return Receipt{}, ErrInvalid
	}
	raw, err := vault.readVaultRegular(&vault.records, recordFilename(operation.RecordID), maximumEnvelopeBytes)
	if err != nil {
		return Receipt{}, fmt.Errorf("read vault record: %w", err)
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
	state, err := decodeAuthorityState(plaintext, PurposeVault)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(state.RootMaterial)
	if state.Binding != operation.Expected {
		return Receipt{}, ErrInvalid
	}
	if state.Binding.Kind == AuthorityAdmission {
		zero(state.RootMaterial)
		zero(state.AdmissionJournal)
		state, info, err = vault.openCurrentAdmissionAuthority(operation.RecordID, password, operation.Expected)
		if err != nil {
			return Receipt{}, err
		}
		return Receipt{Operation: OperationVerifyVaultRecord, RecordID: operation.RecordID, Envelope: info, Authority: authorityReceipt(state), State: RecordActive}, nil
	}
	if err := vault.matchesFloor(state); err != nil {
		return Receipt{}, err
	}
	return Receipt{Operation: OperationVerifyVaultRecord, RecordID: operation.RecordID, Envelope: info, Authority: authorityReceipt(state), State: RecordActive}, nil
}

func (vault *Vault) signNamespaceTransition(ctx context.Context, operation Operation, secrets SecretInput) (Receipt, error) {
	if secrets == nil || operation.Transition == nil || operation.Preparation != nil || operation.Reconciliation != nil || operation.Path != "" ||
		!isZeroAuthorityState(operation.Authority) || !validRecordID(operation.RecordID) {
		return Receipt{}, ErrInvalid
	}
	raw, err := vault.readVaultRegular(&vault.records, recordFilename(operation.RecordID), maximumEnvelopeBytes)
	if err != nil {
		return Receipt{}, fmt.Errorf("read vault record: %w", err)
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
	state, err := decodeAuthorityState(plaintext, PurposeVault)
	if err != nil {
		return Receipt{}, err
	}
	defer zero(state.RootMaterial)
	if state.Binding != operation.Expected || state.Binding.Kind != AuthorityName {
		return Receipt{}, ErrInvalid
	}
	if err := vault.matchesFloor(state); err != nil {
		return Receipt{}, err
	}
	private := ed25519.PrivateKey(append([]byte(nil), state.RootMaterial...))
	defer zero(private)
	if len(private) != ed25519.PrivateKeySize {
		return Receipt{}, ErrInvalid
	}
	public, ok := private.Public().(ed25519.PublicKey)
	if !ok || sha256.Sum256(public) != state.Binding.IDCommitment {
		return Receipt{}, ErrInvalid
	}
	signer := custodyTransitionSigner{private: private, generation: state.Generation, revision: state.Revision}
	proof, err := operation.Transition(&signer)
	defer signer.erase()
	if err != nil {
		return Receipt{}, err
	}
	if !signer.used || subtle.ConstantTimeCompare(proof, signer.signature) != 1 {
		return Receipt{}, ErrInvalid
	}
	return Receipt{Operation: OperationSignNamespaceTransition, RecordID: operation.RecordID,
		Envelope: info, Authority: authorityReceipt(state), State: RecordActive, Proof: append([]byte(nil), proof...)}, nil
}

type custodyTransitionSigner struct {
	private    ed25519.PrivateKey
	signature  []byte
	generation uint64
	revision   uint64
	used       bool
}

func (signer *custodyTransitionSigner) Sign(request authority.TransitionSigningRequest) ([]byte, error) {
	if signer == nil || signer.used || len(signer.private) != ed25519.PrivateKeySize {
		return nil, ErrInvalid
	}
	signer.used = true
	public, ok := signer.private.Public().(ed25519.PublicKey)
	generation, revision := request.Predecessor()
	if !ok || request.Authority() != [ed25519.PublicKeySize]byte(public) ||
		generation != signer.generation || revision != signer.revision {
		return nil, ErrInvalid
	}
	signer.signature = ed25519.Sign(signer.private, request.Transcript())
	return append([]byte(nil), signer.signature...), nil
}

func (signer *custodyTransitionSigner) erase() {
	if signer == nil {
		return
	}
	zero(signer.private)
	zero(signer.signature)
	signer.private, signer.signature = nil, nil
}

func (vault *Vault) readPassword(ctx context.Context, input SecretInput, prompt SecretPrompt) ([]byte, error) {
	password, err := input.ReadSecret(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("read custody secret: %w", err)
	}
	if err := validatePassword(password); err != nil {
		zero(password)
		return nil, err
	}
	if err := vault.validateFilesystem(); err != nil {
		zero(password)
		return nil, err
	}
	return password, nil
}

func (vault *Vault) confirm(ctx context.Context, input SecretInput, prompt ConfirmationPrompt) (bool, error) {
	confirmed, err := input.Confirm(ctx, prompt)
	if err != nil {
		return false, err
	}
	if err := vault.validateFilesystem(); err != nil {
		return false, err
	}
	return confirmed, nil
}

func (vault *Vault) writeRecord(recordID string, body []byte) error {
	return vault.writeRecordIn(&vault.records, recordID, body)
}

func (vault *Vault) writeQuarantineRecord(recordID string, body []byte) error {
	return vault.writeRecordIn(&vault.quarantine, recordID, body)
}

func (vault *Vault) writeRecordIn(directory *vaultDirectory, recordID string, body []byte) error {
	name := recordFilename(recordID)
	if err := vault.reserveRecordSpace(int64(len(body))); err != nil {
		return err
	}
	file, temporary, err := vault.createVaultTemporary(directory, ".record-")
	if err != nil {
		return fmt.Errorf("create encrypted vault temporary: %w", err)
	}
	defer directory.root.Remove(temporary)
	if _, err := file.Write(body); err != nil {
		_ = file.Close()
		return fmt.Errorf("write vault record: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("flush vault record: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close vault record: %w", err)
	}
	if _, err := directory.root.Lstat(name); err == nil {
		return fmt.Errorf("vault record collision: %w", ErrInvalid)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect vault record destination: %w", err)
	}
	if err := directory.root.Rename(temporary, name); err != nil {
		return fmt.Errorf("publish vault record: %w", err)
	}
	if err := vault.syncVaultDirectory(directory); err != nil {
		return fmt.Errorf("flush vault record directory: %w", err)
	}
	if err := vault.verifyPersistedEnvelope(directory, name, body); err != nil {
		_ = directory.root.Remove(name)
		return err
	}
	return nil
}

// verifyPersistedEnvelope confirms that the completed encrypted bytes were
// published unchanged and still meet the canonical envelope profile. It does
// not run another KDF: one custody operation has one explicit password attempt.
func (vault *Vault) verifyPersistedEnvelope(directory *vaultDirectory, name string, expected []byte) error {
	persisted, err := vault.readVaultRegular(directory, name, maximumEnvelopeBytes)
	if err != nil {
		return fmt.Errorf("reopen encrypted vault record: %w", err)
	}
	defer zero(persisted)
	if !bytes.Equal(persisted, expected) {
		return ErrInvalid
	}
	if _, err := inspectEnvelope(persisted); err != nil {
		return err
	}
	return nil
}

func (vault *Vault) reserveRecordSpace(incoming int64) error {
	var count int
	var total int64
	for _, directory := range []*vaultDirectory{&vault.records, &vault.quarantine} {
		entries, err := vault.readVaultDirectory(directory)
		if err != nil {
			return fmt.Errorf("list vault records: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !validRecordFilename(entry.Name()) {
				return fmt.Errorf("vault record root: %w", ErrInvalid)
			}
			file, err := vault.openVaultRegular(directory, entry.Name())
			if err != nil {
				return fmt.Errorf("inspect vault record: %w", err)
			}
			info, err := file.Stat()
			closeErr := file.Close()
			if err != nil || closeErr != nil {
				return fmt.Errorf("inspect vault record: %w", ErrInvalid)
			}
			count++
			total += info.Size()
		}
	}
	if count >= maximumVaultRecords || incoming > maximumVaultBytes || total > maximumVaultBytes-incoming {
		return ErrInvalid
	}
	return nil
}

func (vault *Vault) isEmpty() (bool, error) {
	for _, directory := range []*vaultDirectory{&vault.records, &vault.quarantine} {
		entries, err := vault.readVaultDirectory(directory)
		if err != nil {
			return false, fmt.Errorf("list vault records: %w", err)
		}
		if len(entries) != 0 {
			return false, nil
		}
	}
	entries, err := vault.readVaultDirectory(&vault.root)
	if err != nil {
		return false, fmt.Errorf("list vault root: %w", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "admission-ledger-") {
			return false, nil
		}
	}
	return true, nil
}

func validRecordFilename(value string) bool {
	if len(value) != len("record-")+32+len(".json") || value[:len("record-")] != "record-" || value[len(value)-len(".json"):] != ".json" {
		return false
	}
	return validRecordID(value[len("record-") : len(value)-len(".json")])
}

func readEnvelopeFile(path string) ([]byte, error) {
	return readExternalRegularFile(path, maximumEnvelopeBytes)
}

func readSmallFile(path string) ([]byte, error) {
	return readExternalRegularFile(path, maximumFloorBytes)
}

func recordFilename(recordID string) string { return "record-" + recordID + ".json" }

func freshRecordID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, bytes); err != nil {
		return "", fmt.Errorf("record identifier: %w", err)
	}
	defer zero(bytes)
	return hex.EncodeToString(bytes), nil
}

func validRecordID(value string) bool {
	if len(value) != 32 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}

func authorityReceipt(state AuthorityState) AuthorityReceipt {
	return AuthorityReceipt{Binding: state.Binding, Generation: state.Generation, Revision: state.Revision, Watermarks: append([]Watermark(nil), state.Watermarks...)}
}
