package admission

import (
	"crypto/ed25519"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuerprofile"
)

// PermissionSignerScope names the public signer scope Custody certifies.
type PermissionSignerScope = issuerprofile.PermissionSignerScope

// DecodePermissionSignerScope validates the exact public request to Custody.
func DecodePermissionSignerScope(raw []byte) (PermissionSignerScope, error) {
	return issuerprofile.DecodePermissionSignerScope(raw)
}

// DelegatePermissionSigner authenticates the purpose-bound public scope.
func DelegatePermissionSigner(scope PermissionSignerScope, key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize || [32]byte(key[ed25519.SeedSize:]) == scope.Signer {
		return nil, errors.New("invalid permission signer separation")
	}
	raw, err := scope.Encode()
	if err != nil {
		return nil, err
	}
	transcript, err := scope.DelegationTranscript()
	if err != nil {
		return nil, err
	}
	return append(raw, ed25519.Sign(key, transcript)...), nil
}
