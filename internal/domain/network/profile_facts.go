package network

import "time"

// TokenKey is copied public inventory from an authenticated role profile.
// Admission's format owner validates its canonical SPKI and hour cohorts;
// Network retains the inventory under the accepted profile identity.
type TokenKey struct {
	WindowStart time.Time
	Class       uint8
	SPKI        [346]byte
}

// ProfileFacts binds the public issuance inventory to the same generation as
// membership. These supplied facts contain no authentication capability or
// private signing material. Only the opened application can authenticate and
// commit their source before constructing a runtime observation.
type ProfileFacts struct {
	ProfileBinding
	IssuanceAuthorityKey, IssuerNodeID                          [32]byte
	PermissionSignerKey, ScheduleSignerKey, AuthorizationNodeID [32]byte
	PermissionDelegation                                        [176]byte
	IssuerDutyGeneration                                        uint64
	TokenKeys                                                   []TokenKey
}

func (profile ProfileFacts) copied() ProfileFacts {
	profile.TokenKeys = append([]TokenKey(nil), profile.TokenKeys...)
	return profile
}

func (profile ProfileFacts) matchesIssuer(membership Membership) bool {
	index, exists := membership.byNode[profile.IssuerNodeID]
	if profile.IssuanceAuthorityKey == [32]byte{} || profile.IssuerNodeID == [32]byte{} || profile.IssuerDutyGeneration == 0 || len(profile.TokenKeys) == 0 || len(profile.TokenKeys) > 18 || !exists || index < 0 || membership.members[index].DutyGeneration != profile.IssuerDutyGeneration {
		return false
	}
	if profile.PermissionSignerKey == [32]byte{} && profile.ScheduleSignerKey == [32]byte{} && profile.AuthorizationNodeID == [32]byte{} {
		return true
	}
	issuer := membership.members[index]
	auth, found := membership.byNode[profile.AuthorizationNodeID]
	if !found || auth < 0 || issuer.RoleDomain != 2 || issuer.Subrole != 6 || profile.AuthorizationNodeID == [32]byte{} || profile.AuthorizationNodeID == profile.IssuerNodeID {
		return false
	}
	destination := membership.members[auth]
	if destination.RoleDomain != 2 || destination.Subrole != 7 || destination.FamilyID == issuer.FamilyID || destination.PublicKey == issuer.PublicKey {
		return false
	}
	if profile.PermissionSignerKey == [32]byte{} || profile.ScheduleSignerKey == [32]byte{} || profile.PermissionSignerKey == profile.ScheduleSignerKey || profile.PermissionSignerKey == profile.IssuanceAuthorityKey || profile.ScheduleSignerKey == profile.IssuanceAuthorityKey {
		return false
	}
	for _, member := range membership.members {
		if member.PublicKey == profile.PermissionSignerKey || member.PublicKey == profile.ScheduleSignerKey || member.PublicKey == profile.IssuanceAuthorityKey {
			return false
		}
	}
	return true
}
