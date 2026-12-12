package network

import (
	"errors"
	"time"
)

// ProfileBinding identifies the authenticated role statement within one
// accepted generation. Issuer inventory remains copied public profile data.
type ProfileBinding struct {
	Network, Generation, EpochDigest, Digest [32]byte
	Epoch                                    uint64
	NotBefore, NotAfter                      time.Time
}

// AcceptedState is the coherent domain value reconstructed after acceptance
// or recovery. It has no transport, storage, goroutine or process-resource owner.
// Only a trusted observation of this value can produce a RuntimeView.
type AcceptedState struct {
	epoch      EpochFacts
	profile    ProfileFacts
	membership Membership
}

func BindAcceptedState(epoch EpochFacts, generation [32]byte, profile ProfileFacts, membership Membership) (AcceptedState, error) {
	if !epoch.valid() || generation == [32]byte{} || profile.Digest == [32]byte{} || profile.Network != epoch.Network ||
		profile.Generation != generation || profile.EpochDigest != epoch.Digest || profile.Epoch != epoch.Number ||
		profile.NotBefore.Before(epoch.ValidFrom) || profile.NotAfter.After(epoch.ValidUntil) || !profile.NotAfter.After(profile.NotBefore) || len(membership.members) == 0 || membership.profile != profile.ProfileBinding || !profile.matchesIssuer(membership) {
		return AcceptedState{}, errors.New("profile and membership do not belong to accepted network generation")
	}
	return AcceptedState{epoch: epoch, profile: profile.copied(), membership: membership}, nil
}

// SameRecoveryDuties compares retained duties across authenticated Epochs.
// Recovery may inspect expired history. Live use still requires Observe.
func (previous *AcceptedState) SameRecoveryDuties(next *AcceptedState) bool {
	if previous == nil || next == nil || previous.epoch.Network != next.epoch.Network {
		return false
	}
	a, b := &previous.profile, &next.profile
	if a.PermissionSignerKey != b.PermissionSignerKey || a.ScheduleSignerKey != b.ScheduleSignerKey ||
		a.AuthorizationNodeID != b.AuthorizationNodeID || a.IssuanceAuthorityKey != b.IssuanceAuthorityKey ||
		a.IssuerNodeID != b.IssuerNodeID {
		return false
	}
	old, members := previous.membership.members, next.membership.members
	if len(old) == 0 || len(old) != len(members) {
		return false
	}
	for i := range members {
		p, m := &old[i], &members[i]
		if p.NodeID != m.NodeID || p.PublicKey != m.PublicKey || p.FamilyID != m.FamilyID ||
			p.DutyGeneration != m.DutyGeneration || p.RoleDomain != m.RoleDomain ||
			p.Subrole != m.Subrole || p.CarrierProfile != m.CarrierProfile {
			return false
		}
	}
	return true
}

// RuntimeView is an immutable, bounded observation, never an operation lease.
// Consumers must obtain a new observation at their existing admission points.
type RuntimeView struct {
	accepted AcceptedState
	observed TrustedTime
}

func (accepted AcceptedState) Observe(observed TrustedTime) (RuntimeView, error) {
	// The value receiver is a private copy. Only its observation time changes;
	// the immutable member records and indexes stay shared.
	accepted.membership = accepted.membership.Observe(observed.Instant())
	view := RuntimeView{accepted: accepted, observed: observed}
	if err := view.Check(observed.Instant()); err != nil {
		return RuntimeView{}, err
	}
	return view, nil
}

func (view RuntimeView) ObservedAt() time.Time { return view.observed.Instant() }

// Profile returns copied public facts from the same accepted generation as
// members and trusted time. The signed interval is not shortened to any one
// member's operation horizon, and issuer reachability does not grant authority.
func (view RuntimeView) Profile() ProfileFacts { return view.accepted.profile.copied() }

// ProfileBinding returns the authenticated binding without copying the full
// token-key inventory; identity-only callers avoid the program-sized copy
// (audit NW-2).
func (view RuntimeView) ProfileBinding() ProfileBinding { return view.accepted.profile.ProfileBinding }

// AuthorizationNodeID is the sole signed destination of a Permission exchange.
func (view RuntimeView) AuthorizationNodeID() [32]byte {
	return view.accepted.profile.AuthorizationNodeID
}

// IssuerNodeID returns the profile-selected issuer identity without copying
// the token-key inventory (audit NW-2). Live duty remains a separate Member
// check; this identity alone grants no issuance authority.
func (view RuntimeView) IssuerNodeID() [32]byte { return view.accepted.profile.IssuerNodeID }

func (view RuntimeView) Check(now time.Time) error {
	observed := view.ObservedAt()
	if observed.IsZero() || now.IsZero() || !view.accepted.epoch.valid() {
		return errors.New("network observation is unavailable")
	}
	if now.Before(observed) {
		now = observed
	}
	profile := view.accepted.profile
	if now.Before(profile.NotBefore) || !now.Before(profile.NotAfter) || !now.Before(view.accepted.epoch.ValidUntil) {
		return errors.New("network observation is no longer current")
	}
	return nil
}

func (view RuntimeView) Members() []Member { return view.accepted.membership.Members() }

func (view RuntimeView) Member(id [32]byte, now time.Time) (Member, error) {
	if err := view.Check(now); err != nil {
		return Member{}, err
	}
	return view.accepted.membership.Member(id, now)
}

func (view RuntimeView) MemberByKey(key [32]byte, now time.Time) (Member, error) {
	if err := view.Check(now); err != nil {
		return Member{}, err
	}
	return view.accepted.membership.MemberByKey(key, now)
}
