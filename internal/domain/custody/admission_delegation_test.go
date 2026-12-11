package custody

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

func TestDelegateAdmissionSignerPinsExactDutyAndPurpose(t *testing.T) {
	vault, err := Open(VaultConfig{Root: testVaultPath(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	password := []byte("closed admission authority password")
	binding := AuthorityBinding{Environment: [32]byte{1}, Network: [32]byte{2}, Root: [32]byte{3}, Kind: AuthorityAdmission}
	created, err := vault.Execute(t.Context(), Operation{Kind: OperationCreateAdmissionAuthority, Binding: binding}, &sequenceSecrets{values: [][]byte{password, password}})
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	scope := admission.PermissionSignerScope{Network: binding.Network, Issuer: [32]byte{4}, Duty: 3, Signer: [32]byte(pub)}
	operate := func(s admission.PermissionSignerScope, changeCommitment bool) (Receipt, error) {
		raw, err := s.Encode()
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(raw)
		if changeCommitment {
			hash[0] ^= 1
		}
		return vault.Execute(t.Context(), Operation{Kind: OperationDelegateAdmissionSigner, RecordID: created.RecordID, Expected: created.Authority.Binding, AdmissionRequest: raw, AdmissionRequestCommitment: hash}, &sequenceSecrets{values: [][]byte{password}})
	}
	first, err := operate(scope, false)
	if err != nil {
		t.Fatal(err)
	}
	authority := created.AdmissionAuthority.Public[:]
	if err := scope.VerifyDelegation(first.AdmissionDelegation, authority); err != nil {
		t.Fatal(err)
	}
	retry, err := operate(scope, false)
	if err != nil || !bytes.Equal(first.AdmissionDelegation, retry.AdmissionDelegation) {
		t.Fatal("delegation retry changed", err)
	}
	if _, err := operate(scope, true); !errors.Is(err, ErrInvalid) {
		t.Fatal("commitment mismatch", err)
	}
	wrong := scope
	wrong.Network[0] ^= 1
	if _, err := operate(wrong, false); !errors.Is(err, ErrInvalid) {
		t.Fatal("wrong network", err)
	}
	wrong = scope
	wrong.Signer = created.AdmissionAuthority.Public
	if _, err := operate(wrong, false); !errors.Is(err, ErrInvalid) {
		t.Fatal("delegated offline key", err)
	}
	for _, mutate := range []func(*admission.PermissionSignerScope){
		func(s *admission.PermissionSignerScope) { s.Signer[0] ^= 1 }, func(s *admission.PermissionSignerScope) { s.Issuer[0] ^= 1 }, func(s *admission.PermissionSignerScope) { s.Network[0] ^= 1 }, func(s *admission.PermissionSignerScope) { s.Duty++ },
	} {
		wrong = scope
		mutate(&wrong)
		if err := wrong.VerifyDelegation(first.AdmissionDelegation, authority); err == nil {
			t.Fatal("accepted different scope")
		}
	}
	if err := scope.VerifyDelegation(first.AdmissionDelegation, pub); err == nil {
		t.Fatal("self-delegation accepted")
	}
	first.AdmissionDelegation[len(first.AdmissionDelegation)-1] ^= 1
	if err := scope.VerifyDelegation(first.AdmissionDelegation, authority); err == nil {
		t.Fatal("accepted damaged certificate")
	}
}
