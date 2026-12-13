package admission

import (
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuerprofile"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

// AuthorityFacts are the independently authenticated facts supplied for one
// operation. Admission checks their binding; it cannot create Network authority.
// The provider must re-observe its authority at each operation boundary.
type AuthorityFacts struct {
	NetworkID, StateGeneration, StateDigest [32]byte
	Digest, IssuanceAuthorityKey            [32]byte
	IssuerNodeID                            [32]byte
	PermissionSignerKey                     [32]byte
	PermissionDelegation                    [issuerprofile.PermissionDelegationSize]byte
	IssuerDutyGeneration                    uint64
	Epoch                                   uint64
	NotBefore, NotAfter                     time.Time
	TokenKeyCount                           uint8
	TokenKeys                               [18]TokenKey
}

// TokenKey is one exact class/hour public issuance key, copied by value.
type TokenKey struct {
	WindowStart time.Time
	Class       uint8
	SPKI        [issuerprofile.TokenSPKISize]byte
}

// ValidateAt checks consistency of supplied facts, never their authenticity.
func (p AuthorityFacts) ValidateAt(now time.Time) error {
	if now.IsZero() || p.NetworkID == [32]byte{} || p.StateGeneration == [32]byte{} || p.StateDigest == [32]byte{} ||
		p.Digest == [32]byte{} || p.IssuanceAuthorityKey == [32]byte{} || p.IssuerNodeID == [32]byte{} || p.IssuerDutyGeneration == 0 ||
		p.TokenKeyCount == 0 || int(p.TokenKeyCount) > len(p.TokenKeys) || now.Before(p.NotBefore) || !now.Before(p.NotAfter) {
		return errors.New("admission facts unavailable")
	}
	keys := make([]issuerprofile.Key, int(p.TokenKeyCount))
	for i, k := range p.TokenKeys[:p.TokenKeyCount] {
		keys[i] = issuerprofile.Key{Class: k.Class, Window: uint64(k.WindowStart.Unix()), SPKI: k.SPKI[:]}
	}
	if p.PermissionSignerKey != [32]byte{} {
		if p.PermissionSignerKey == p.IssuanceAuthorityKey {
			return errors.New("delegated signer equals offline authority")
		}
		return issuerprofile.ValidateShortCohorts(p.NotBefore, p.NotAfter, keys)
	}
	return issuerprofile.ValidateCohorts(p.NotBefore, p.NotAfter, keys)
}

// FactsFromNetworkProfile copies the binding and public issuance inventory from
// one supplied Network profile. It authenticates nothing and grants no operation
// authority. Callers must observe the original State at each required effect.
// An oversized inventory yields zero, non-accepting facts.
func FactsFromNetworkProfile(profile network.ProfileFacts) AuthorityFacts {
	// The hourly allocation projection cannot consume a delegated mandate.
	if profile.PermissionSignerKey != [32]byte{} || profile.ScheduleSignerKey != [32]byte{} || profile.AuthorizationNodeID != [32]byte{} {
		return AuthorityFacts{}
	}
	return copyAuthorityFacts(profile)
}

// IssuerFactsFromNetworkProfile carries the independent signer pin to the
// Issuer. The retained ledger verifies the original offline certificate.
// Callers obtain the profile from their current Network observation.
func IssuerFactsFromNetworkProfile(profile network.ProfileFacts) AuthorityFacts {
	if profile.PermissionSignerKey == [32]byte{} {
		// The hourly projection also rejects a partial delegation.
		return FactsFromNetworkProfile(profile)
	}
	if profile.ScheduleSignerKey == [32]byte{} || profile.AuthorizationNodeID == [32]byte{} ||
		profile.AuthorizationNodeID == profile.IssuerNodeID || profile.ScheduleSignerKey == profile.PermissionSignerKey || profile.PermissionSignerKey == profile.IssuanceAuthorityKey ||
		profile.ScheduleSignerKey == profile.IssuanceAuthorityKey {
		return AuthorityFacts{}
	}
	return copyAuthorityFacts(profile)
}

func copyAuthorityFacts(profile network.ProfileFacts) AuthorityFacts {
	if len(profile.TokenKeys) > len((AuthorityFacts{}).TokenKeys) {
		return AuthorityFacts{}
	}
	authority := AuthorityFacts{
		NetworkID:           profile.Network,
		PermissionSignerKey: profile.PermissionSignerKey, PermissionDelegation: profile.PermissionDelegation,
		StateGeneration:      profile.Generation,
		StateDigest:          profile.EpochDigest,
		Digest:               profile.Digest,
		IssuanceAuthorityKey: profile.IssuanceAuthorityKey,
		IssuerNodeID:         profile.IssuerNodeID,
		IssuerDutyGeneration: profile.IssuerDutyGeneration,
		Epoch:                profile.Epoch,
		NotBefore:            profile.NotBefore,
		NotAfter:             profile.NotAfter,
		TokenKeyCount:        uint8(len(profile.TokenKeys)),
	}
	for i, key := range profile.TokenKeys {
		authority.TokenKeys[i] = TokenKey{
			WindowStart: key.WindowStart,
			Class:       key.Class,
			SPKI:        key.SPKI,
		}
	}
	return authority
}

// IssuingCohort selects the newest scheduled class-key interval at now.
// The delegated schedule is anchored at the signed profile's first second.
func IssuingCohort(start, now time.Time, delegated bool) time.Time {
	if !delegated {
		return now.UTC().Truncate(time.Hour)
	}
	if now.Before(start) {
		return time.Time{}
	}
	return start.UTC().Add(now.Sub(start).Truncate(30 * time.Minute))
}

// RedeemableCohort checks the remaining lifetime of an already issued token.
// Callers separately check current authority and the exact signed key inventory.
func RedeemableCohort(window, now time.Time, delegated bool) bool {
	if !delegated {
		return window == now.UTC().Truncate(time.Hour)
	}
	return !now.Before(window) && now.Before(window.Add(32*time.Minute))
}
