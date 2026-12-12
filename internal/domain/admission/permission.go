package admission

import (
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math"
	"time"
)

// PermissionSize is the exact canonical signed permission length in bytes.
const PermissionSize = 228

const (
	shortPermissionMagic  = "ARDSPM01"
	ShortPermissionSize   = PermissionSize + len(shortPermissionMagic) + 1
	shortPermissionDomain = "ardents-short-permission-v1\x00"
)

var permissionDomain = []byte("ardents-issuance-permission-v1\x00")

// Permission is one closed allocation. Its signed purpose selects hourly or
// delegated short authority. It has no
// Target, Name, Persona, transport identity, or issuer-selected endpoint.
type Permission struct {
	NetworkID, IssuerNodeID, PermissionID, HolderKey [32]byte
	DutyGeneration                                   uint64
	NotBefore, NotAfter                              time.Time
	Maxima                                           [3]uint32
	Signature                                        [ed25519.SignatureSize]byte
	Delegated                                        bool  `json:",omitzero"`
	BootstrapBatches                                 uint8 `json:",omitzero"`
}

// EncodePermission returns the exact signed document for this Permission purpose.
func EncodePermission(permission Permission) ([]byte, error) {
	if err := validatePermission(permission); err != nil {
		return nil, err
	}
	raw := permissionUnsigned(permission)
	return append(raw, permission.Signature[:]...), nil
}

// DecodePermission parses one canonical fixed-size permission without
// accepting a caller-provided validity result.
func DecodePermission(raw []byte) (Permission, error) {
	return decodePermission(raw, true)
}
func decodePermission(raw []byte, requireSignature bool) (Permission, error) {
	permission := Permission{}
	switch len(raw) {
	case PermissionSize:
	case ShortPermissionSize:
		if string(raw[:len(shortPermissionMagic)]) != shortPermissionMagic {
			return Permission{}, errors.New("short permission framing is invalid")
		}
		permission.Delegated = true
		permission.BootstrapBatches = raw[len(shortPermissionMagic)]
		raw = raw[len(shortPermissionMagic)+1:]
	default:
		return Permission{}, errors.New("permission framing is invalid")
	}
	offset := 0
	for _, field := range []*[32]byte{&permission.NetworkID, &permission.IssuerNodeID} {
		copy(field[:], raw[offset:offset+32])
		offset += 32
	}
	permission.DutyGeneration = binary.BigEndian.Uint64(raw[offset : offset+8])
	offset += 8
	for _, field := range []*[32]byte{&permission.PermissionID, &permission.HolderKey} {
		copy(field[:], raw[offset:offset+32])
		offset += 32
	}
	permission.NotBefore = time.Unix(int64(binary.BigEndian.Uint64(raw[offset:offset+8])), 0).UTC()
	offset += 8
	permission.NotAfter = time.Unix(int64(binary.BigEndian.Uint64(raw[offset:offset+8])), 0).UTC()
	offset += 8
	for index := range permission.Maxima {
		permission.Maxima[index] = binary.BigEndian.Uint32(raw[offset : offset+4])
		offset += 4
	}
	copy(permission.Signature[:], raw[offset:])
	if err := validatePermissionFields(permission); err != nil {
		return Permission{}, err
	}
	if requireSignature && permission.Signature == [ed25519.SignatureSize]byte{} {
		return Permission{}, errors.New("permission signature is invalid")
	}
	return permission, nil
}

// VerifyPermission checks the exact authority signature and current bounded
// permission facts. Authority selection remains State's narrow projection.
func VerifyPermission(permission Permission, authority ed25519.PublicKey, network, issuer [32]byte, duty uint64, now time.Time) error {
	if permission.Delegated {
		return errors.New("delegated permission requires a certified signer")
	}
	if err := validatePermission(permission); err != nil {
		return err
	}
	if len(authority) != ed25519.PublicKeySize || permission.NetworkID != network || permission.IssuerNodeID != issuer ||
		permission.DutyGeneration != duty || now.Before(permission.NotBefore) || !now.Before(permission.NotAfter) {
		return errors.New("permission does not match closed admission authority")
	}
	if !ed25519.Verify(authority, PermissionTranscript(permission), permission.Signature[:]) {
		return errors.New("permission signature is invalid")
	}
	return nil
}

// VerifyCurrentPermission requires the signed grant to match the mode and
// offline authority of this independently observed profile.
func VerifyCurrentPermission(p Permission, facts AuthorityFacts, now time.Time) error {
	if facts.PermissionSignerKey == [32]byte{} {
		return VerifyPermission(p, facts.IssuanceAuthorityKey[:], facts.NetworkID, facts.IssuerNodeID, facts.IssuerDutyGeneration, now)
	}
	scope := PermissionSignerScope{Network: facts.NetworkID, Issuer: facts.IssuerNodeID, Duty: facts.IssuerDutyGeneration, Signer: facts.PermissionSignerKey}
	if !p.Delegated || validatePermission(p) != nil || p.NetworkID != scope.Network || p.IssuerNodeID != scope.Issuer || p.DutyGeneration != scope.Duty || p.NotBefore.Before(facts.NotBefore) || p.NotAfter.After(facts.NotAfter) || now.Before(p.NotBefore) || !now.Before(p.NotAfter) || scope.VerifyDelegation(facts.PermissionDelegation[:], facts.IssuanceAuthorityKey[:]) != nil || !ed25519.Verify(scope.Signer[:], PermissionTranscript(p), p.Signature[:]) {
		return errors.New("invalid delegated Permission")
	}
	return nil
}

// PermissionTranscript returns the exact domain-separated bytes the closed
// admission authority signs for one permission. Exporting it keeps the
// signature grammar single-sourced: Custody signs through it instead of
// duplicating the canonical layout.
func PermissionTranscript(permission Permission) []byte {
	if permission.Delegated {
		return append([]byte(shortPermissionDomain), permissionUnsigned(permission)...)
	}
	transcript := make([]byte, 0, len(permissionDomain)+PermissionSize-ed25519.SignatureSize)
	transcript = append(transcript, permissionDomain...)
	return append(transcript, permissionUnsigned(permission)...)
}

func permissionUnsigned(permission Permission) []byte {
	raw := make([]byte, 0, PermissionSize-ed25519.SignatureSize)
	if permission.Delegated {
		raw = append(raw, shortPermissionMagic...)
		raw = append(raw, permission.BootstrapBatches)
	}
	for _, field := range [][32]byte{permission.NetworkID, permission.IssuerNodeID} {
		raw = append(raw, field[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, permission.DutyGeneration)
	for _, field := range [][32]byte{permission.PermissionID, permission.HolderKey} {
		raw = append(raw, field[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, uint64(permission.NotBefore.Unix()))
	raw = binary.BigEndian.AppendUint64(raw, uint64(permission.NotAfter.Unix()))
	for _, maximum := range permission.Maxima {
		raw = binary.BigEndian.AppendUint32(raw, maximum)
	}
	return raw
}

func validatePermission(permission Permission) error {
	if err := validatePermissionFields(permission); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(permission.Signature[:], make([]byte, ed25519.SignatureSize)) == 1 {
		return errors.New("permission signature is invalid")
	}
	return nil
}
func validatePermissionFields(permission Permission) error {
	if permission.NetworkID == [32]byte{} || permission.IssuerNodeID == [32]byte{} || permission.PermissionID == [32]byte{} ||
		permission.HolderKey == [32]byte{} || permission.DutyGeneration == 0 || permission.NotBefore.IsZero() || permission.NotBefore != permission.NotBefore.UTC() ||
		permission.NotBefore.Unix() < 0 {
		return errors.New("permission facts are invalid")
	}
	if permission.Delegated {
		duration := permission.NotAfter.Sub(permission.NotBefore)
		if permission.NotBefore.Unix() > math.MaxInt64-120 || permission.NotBefore.Nanosecond() != 0 || permission.NotAfter != permission.NotAfter.UTC() || permission.NotAfter.Nanosecond() != 0 || duration <= 0 || duration > 120*time.Second ||
			permission.BootstrapBatches != 0 && permission.BootstrapBatches != 2 || permission.Maxima[0] > 32 || permission.Maxima[1] > 32 || permission.Maxima[2] > 2 {
			return errors.New("short permission exceeds grant bounds")
		}
	} else if permission.BootstrapBatches != 0 || permission.NotBefore.Unix() > math.MaxInt64-3600 || permission.NotBefore.Truncate(time.Hour) != permission.NotBefore || !permission.NotAfter.Equal(permission.NotBefore.Add(time.Hour)) {
		return errors.New("permission facts are invalid")
	}
	any := false
	for _, maximum := range permission.Maxima {
		if maximum > 65536 {
			return errors.New("permission maximum is invalid")
		}
		any = any || maximum > 0
	}
	if !any {
		return errors.New("permission maximum is invalid")
	}
	return nil
}
