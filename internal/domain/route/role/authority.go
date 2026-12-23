package role

import (
	"crypto/rand"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// Authority retains an exact duty from one coherent observation. Current is
// invoked outside transport locks; an observation never becomes a live lease.
type Authority struct {
	Current func() (network.RuntimeView, error)
	Duty    network.RetainedDuty
	Profile network.ProfileBinding
}

// FreshHello creates a fresh channel nonce from the retained original recipient
// and bounds. Those facts grant no authority: the fresh observation after nonce
// creation validates the complete HELLO before handoff. Callers still check
// around I/O.
func (a Authority) FreshHello(end time.Time, purpose ardp.Purpose, outer bool) (ardp.Hello, error) {
	p := a.Profile
	h := ardp.Hello{NetworkID: p.Network, StateGeneration: p.Generation, StateDigest: p.EpochDigest, ProfileDigest: p.Digest,
		RecipientNodeID: a.Duty.NodeID, RecipientDutyGeneration: a.Duty.RecordGeneration, Purpose: purpose, Deadline: end}
	if _, err := rand.Read(h.ChannelNonce[:]); err != nil {
		return ardp.Hello{}, err
	}
	if _, err := a.Hello(h, outer); err != nil {
		return ardp.Hello{}, err
	}
	return h, nil
}

// Member reobserves the original exact duty and profile; it never rebinds them.
func (a Authority) Member() (network.Member, error) {
	_, member, err := a.ObserveMember()
	return member, err
}

// ObserveMember performs one actual fresh owner observation. The immutable
// projection is usable only at this operation's current effect boundary.
func (a Authority) ObserveMember() (network.RuntimeView, network.Member, error) {
	if a.Current == nil {
		return network.RuntimeView{}, network.Member{}, errors.New("route observer absent")
	}
	v, err := a.Current()
	if err != nil {
		return network.RuntimeView{}, network.Member{}, err
	}
	member, err := a.memberIn(v)
	if err != nil {
		return network.RuntimeView{}, network.Member{}, err
	}
	return v, member, nil
}

// CheckPeerDuty reobserves both ends of an established outbound Node Carrier
// from the same local State at this frame boundary.
func (a Authority) CheckPeerDuty(duty network.RetainedDuty, profile network.ProfileBinding) error {
	v, _, err := a.ObserveMember()
	if err != nil {
		return err
	}
	peer := Authority{Duty: duty, Profile: profile}
	_, err = peer.memberIn(v)
	return err
}

func (a Authority) memberIn(v network.RuntimeView) (network.Member, error) {
	if v.ProfileBinding() != a.Profile {
		return network.Member{}, errors.New("route profile changed")
	}
	member, err := v.MemberForDuty(a.Duty, time.Now())
	if err != nil {
		return network.Member{}, err
	}
	if !route.CarrierPermitted(member.CarrierProfile) {
		return network.Member{}, errors.New("route Carrier profile is unsupported")
	}
	return member, nil
}

// Hello checks this channel against the original duty, purpose and bounds.
func (a Authority) Hello(h ardp.Hello, outer bool) (network.Member, error) {
	_, member, err := a.ObserveHello(h, outer)
	return member, err
}

// ObserveHello retains one coherent fresh State projection for the receiving
// operation's HELLO and adjacent-peer checks. It supplies no reusable permit:
// callers repeat the entire observation across I/O/effect boundaries. A failure
// returns neither partial facts nor a previous accepting projection.
func (a Authority) ObserveHello(h ardp.Hello, outer bool) (network.RuntimeView, network.Member, error) {
	v, m, err := a.ObserveMember()
	if err != nil {
		return network.RuntimeView{}, m, err
	}
	if h.Purpose == ardp.PurposeAuthorization && (outer || v.AuthorizationNodeID() != m.NodeID) {
		return network.RuntimeView{}, network.Member{}, errors.New("authorization duty differs from current profile")
	}
	if !a.matchesHello(h, m, time.Now()) || (outer && h.Purpose != ardp.PurposeForwarding) ||
		(!outer && !route.PurposePermitsDuty(uint8(h.Purpose), m.RoleDomain, m.Subrole)) {
		return network.RuntimeView{}, network.Member{}, errors.New("route HELLO binding unavailable")
	}
	return v, m, nil
}

// CheckJoinPair observes the receiving duty once for the two original HELLOs
// on the same Rendezvous output. Both sides keep their own binding and deadline.
func (a Authority) CheckJoinPair(first, second ardp.Hello) error {
	_, member, err := a.ObserveMember()
	if err != nil {
		return err
	}
	now := time.Now()
	if first.Purpose != ardp.PurposeDataJoin || second.Purpose != ardp.PurposeDataJoin ||
		!route.PurposePermitsDuty(uint8(ardp.PurposeDataJoin), member.RoleDomain, member.Subrole) ||
		!a.matchesHello(first, member, now) || !a.matchesHello(second, member, now) {
		return errors.New("route JOIN HELLO binding unavailable")
	}
	return nil
}

func (a Authority) matchesHello(h ardp.Hello, member network.Member, now time.Time) bool {
	p := a.Profile
	return h.NetworkID == p.Network && h.StateGeneration == p.Generation && h.StateDigest == p.EpochDigest &&
		h.ProfileDigest == p.Digest && h.RecipientNodeID == member.NodeID && h.RecipientDutyGeneration == member.DutyGeneration &&
		now.Before(h.Deadline) && !h.Deadline.After(member.NotAfter()) && !h.Deadline.After(p.NotAfter)
}

// Conflicting applies Route's participant exclusion to Network member facts.
func Conflicting(a, b network.Member) bool {
	return route.Conflict(route.Member{NodeID: a.NodeID, PublicKey: a.PublicKey, FamilyID: a.FamilyID}, route.Member{NodeID: b.NodeID, PublicKey: b.PublicKey, FamilyID: b.FamilyID})
}
