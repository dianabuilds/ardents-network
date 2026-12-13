package selection

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route"
)

// IssuerDuty selects only the one authenticated current issuer, excluding all
// identities/families retained by this leg. It never draws a replacement.
func (leg Leg) IssuerDuty(view network.RuntimeView) (network.RetainedDuty, error) {
	return leg.pinnedDuty(view, view.IssuerNodeID(), 6)
}

// AuthorizationDuty selects the distinct signer destination from the signed
// profile under the same retained leg and known-participant exclusions.
func (leg Leg) AuthorizationDuty(view network.RuntimeView) (network.RetainedDuty, error) {
	return leg.pinnedDuty(view, view.AuthorizationNodeID(), 7)
}

func (leg Leg) pinnedDuty(view network.RuntimeView, id [32]byte, subrole uint8) (network.RetainedDuty, error) {
	now := view.ObservedAt()
	if leg.EntryMember.RoleDomain != 1 {
		return network.RetainedDuty{}, errors.New("pinned duty requires original Domain-1 leg")
	}
	if err := leg.Check(view, now); err != nil {
		return network.RetainedDuty{}, err
	}
	member, err := view.Member(id, now)
	if err != nil || !route.CarrierPermitted(member.CarrierProfile) || member.RoleDomain != 2 || member.Subrole != subrole {
		return network.RetainedDuty{}, errors.Join(errors.New("exact current duty unavailable"), err)
	}
	known := append([]route.Member(nil), leg.known...)
	known = append(known, rendezvousPeer(leg.EntryMember), rendezvousPeer(leg.InteriorMember))
	for _, peer := range known {
		if route.Conflict(rendezvousPeer(member), peer) {
			return network.RetainedDuty{}, errors.New("pinned duty conflicts with known participant")
		}
	}
	return view.RetainDuty(member.NodeID, now)
}
