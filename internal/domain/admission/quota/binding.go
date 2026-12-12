package quota

import "github.com/dianabuilds/ardents-network/internal/domain/admission"

import (
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuerprofile"
)

// LedgerBinding is explicitly selected offline evidence, not authenticated live State.
type LedgerBinding struct {
	Network, Issuer, Authority, Profile [32]byte
	Duty                                uint64
	Start, End                          time.Time
	Keys                                []issuerprofile.Key
	PermissionSigner                    [32]byte                                     `json:",omitzero"`
	SignerCertificate                   [issuerprofile.PermissionDelegationSize]byte `json:",omitzero"`
}

func (b LedgerBinding) valid() bool {
	zero := [32]byte{}
	if b.Network == zero || b.Issuer == zero || b.Authority == zero || b.Profile == zero || b.Duty == 0 {
		return false
	}
	if b.PermissionSigner == zero {
		return b.SignerCertificate == [issuerprofile.PermissionDelegationSize]byte{} && issuerprofile.ValidateCohorts(b.Start, b.End, b.Keys) == nil
	}
	scope := issuerprofile.PermissionSignerScope{Network: b.Network, Issuer: b.Issuer, Duty: b.Duty, Signer: b.PermissionSigner}
	return scope.VerifyDelegation(b.SignerCertificate[:], b.Authority[:]) == nil && issuerprofile.ValidateShortCohorts(b.Start, b.End, b.Keys) == nil
}

func (b LedgerBinding) matches(f admission.Facts) bool {
	return b.PermissionSigner == f.PermissionSigner && b.SignerCertificate == f.SignerCertificate && b.Network == f.Network && b.Issuer == f.Issuer && b.Authority == f.Authority && b.Duty == f.Duty && b.Start.Equal(f.DutyNotBefore) && b.End.Equal(f.DutyNotAfter)
}
