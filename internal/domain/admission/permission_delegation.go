package admission

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
)

// PermissionSignerScope identifies the single public key allowed to sign short
// Permissions for one Issuer duty. Eligibility follows the authenticated duty
// and signer pin. The scope carries no holder or enrollment identifier.
type PermissionSignerScope struct {
	Network, Issuer [32]byte
	Duty            uint64
	Signer          [32]byte
}

const (
	signerScopeMagic       = "ARDAPS01"
	signerScopeSize        = len(signerScopeMagic) + 32 + 32 + 8 + 32
	signerDelegationDomain = "ardents-short-permission-delegation-v1\x00"
)

// Encode returns the exact public scope whose commitment is approved offline.
func (s PermissionSignerScope) Encode() ([]byte, error) {
	if s.Network == [32]byte{} || s.Issuer == [32]byte{} || s.Duty == 0 || s.Signer == [32]byte{} {
		return nil, errors.New("incomplete permission signer scope")
	}
	raw := make([]byte, 0, signerScopeSize)
	raw = append(raw, signerScopeMagic...)
	raw = append(raw, s.Network[:]...)
	raw = append(raw, s.Issuer[:]...)
	raw = binary.BigEndian.AppendUint64(raw, s.Duty)
	return append(raw, s.Signer[:]...), nil
}

// DecodePermissionSignerScope reads one exact delegation request.
func DecodePermissionSignerScope(raw []byte) (PermissionSignerScope, error) {
	if len(raw) != signerScopeSize || string(raw[:8]) != signerScopeMagic {
		return PermissionSignerScope{}, errors.New("invalid permission signer scope")
	}
	s := PermissionSignerScope{Network: [32]byte(raw[8:40]), Issuer: [32]byte(raw[40:72]), Duty: binary.BigEndian.Uint64(raw[72:80]), Signer: [32]byte(raw[80:112])}
	_, err := s.Encode()
	return s, err
}

// Delegate signs only the canonical short-Permission signer purpose.
func (s PermissionSignerScope) Delegate(authority ed25519.PrivateKey) ([]byte, error) {
	raw, err := s.Encode()
	if err != nil {
		return nil, err
	}
	if len(authority) != ed25519.PrivateKeySize || bytes.Equal(authority[ed25519.SeedSize:], s.Signer[:]) {
		return nil, errors.New("invalid permission signer separation")
	}
	return append(raw, ed25519.Sign(authority, append([]byte(signerDelegationDomain), raw...))...), nil
}

// VerifyDelegation binds an offline signature to the exact scope selected by
// the caller from current authority, independently of the certificate bytes.
func (s PermissionSignerScope) VerifyDelegation(raw []byte, authority ed25519.PublicKey) error {
	expected, err := s.Encode()
	if err != nil {
		return err
	}
	if len(raw) != signerScopeSize+ed25519.SignatureSize || len(authority) != ed25519.PublicKeySize ||
		bytes.Equal(authority, s.Signer[:]) || !bytes.Equal(expected, raw[:signerScopeSize]) ||
		!ed25519.Verify(authority, append([]byte(signerDelegationDomain), expected...), raw[signerScopeSize:]) {
		return errors.New("invalid permission signer delegation")
	}
	return nil
}
