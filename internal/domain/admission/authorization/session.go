package authorization

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

// Intent preserves the exact body over a reconnect while deriving a fresh
// proof for the new authenticated role TLS channel.
type Intent struct{ request request }

func NewActivation(scope admission.PermissionSignerScope, old, session, replacement [32]byte) (Intent, error) {
	return newIntent(scope, request{operation: activate, key: old, session: session, replacement: replacement})
}

func NewGrant(scope admission.PermissionSignerScope, session, holder [32]byte, sequence uint64, maxima [3]uint32, cold bool) (Intent, error) {
	return newIntent(scope, request{operation: grant, key: session, holder: holder, sequence: sequence, maxima: maxima, cold: cold})
}

func newIntent(scope admission.PermissionSignerScope, r request) (Intent, error) {
	encoded, err := scope.Encode()
	if err != nil {
		return Intent{}, err
	}
	r.scope = sha256.Sum256(encoded)
	if _, err := rand.Read(r.nonce[:]); err != nil {
		return Intent{}, err
	}
	if !r.valid() {
		return Intent{}, errRequest
	}
	return Intent{request: r}, nil
}

func NewStatus(scope admission.PermissionSignerScope, staged, commitment [32]byte) (Intent, error) {
	encoded, err := scope.Encode()
	if err != nil {
		return Intent{}, err
	}
	r := request{operation: status, scope: sha256.Sum256(encoded), key: staged, nonce: commitment}
	if !r.valid() {
		return Intent{}, errRequest
	}
	return Intent{request: r}, nil
}

func (i Intent) Commitment() [32]byte { return sha256.Sum256(i.request.body()) }
func (i Intent) Prove(key ed25519.PrivateKey, exporter [32]byte) ([]byte, error) {
	raw, _, err := i.request.sign(key, exporter)
	return raw, err
}

// VerifyActivation recognizes only the selected signer and exact staged
// replacement and session. A successful status response confirms the staged
// slot even after loss of the volatile session private key.
func VerifyActivation(raw []byte, scope admission.PermissionSignerScope, commitment, replacement, session [32]byte) error {
	encoded, err := scope.Encode()
	const end = 8 + 32*4 + 8
	if err != nil || len(raw) != end+64 || string(raw[:8]) != "ARDPAC01" || [32]byte(raw[8:40]) != sha256.Sum256(encoded) ||
		[32]byte(raw[40:72]) != commitment || [32]byte(raw[72:104]) != replacement || [32]byte(raw[104:136]) != session ||
		!ed25519.Verify(scope.Signer[:], append([]byte("ardents-activation-receipt-v1\x00"), raw[:end]...), raw[end:]) {
		return errConflict
	}
	return nil
}

// CheckGrant binds a returned Permission to the exact session request. The
// Endpoint independently retains the pinned offline certificate and duty.
func (i Intent) CheckGrant(raw []byte, scope admission.PermissionSignerScope, offline ed25519.PublicKey, cert []byte, now time.Time) (admission.Permission, error) {
	p, err := admission.DecodePermission(raw)
	r := i.request
	wantBootstrap := uint8(0)
	if r.cold {
		wantBootstrap = 2
	}
	encoded, scopeErr := scope.Encode()
	if err != nil || scopeErr != nil || r.scope != sha256.Sum256(encoded) || r.operation != grant || !p.Delegated || p.PermissionID != i.Commitment() || p.HolderKey != r.holder ||
		p.NetworkID != scope.Network || p.IssuerNodeID != scope.Issuer || p.DutyGeneration != scope.Duty || p.Maxima != r.maxima || p.BootstrapBatches != wantBootstrap ||
		now.Before(p.NotBefore) || !now.Before(p.NotAfter) || scope.VerifyDelegation(cert, offline) != nil ||
		!ed25519.Verify(scope.Signer[:], admission.PermissionTranscript(p), p.Signature[:]) {
		return admission.Permission{}, errConflict
	}
	return p, nil
}
