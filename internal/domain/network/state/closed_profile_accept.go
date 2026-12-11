package state

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	networkdomain "github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/closedprofile"
	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
)

// ProfileReceipt confirms a committed profile identity, never current authority.
// Consumers obtain runtime facts from the opened owner's CurrentRuntime.
type ProfileReceipt struct {
	Generation, EpochDigest, Digest [32]byte
	Epoch                           uint64
}

// AcceptClosedProfile verifies and durably accepts the sole profile for the
// current closed Route Epoch. A second valid digest becomes durable conflict;
// callers never select a winner by arrival order.
func (s *State) AcceptClosedProfile(raw []byte) (ProfileReceipt, error) {
	return s.acceptClosedProfileWithCommit(raw, s.storage.CommitClosedProfile)
}

func (s *State) acceptClosedProfileWithCommit(raw []byte, commit func(durable.ClosedProfileState, []byte) error) (ProfileReceipt, error) {
	if s.config.permitWork != nil {
		if err := s.config.permitWork(); err != nil {
			return ProfileReceipt{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.current == nil || s.current.Snapshot.Profile != closedRouteProfile || s.distribution.Conflicting {
		return ProfileReceipt{}, errors.New("closed profile is unavailable")
	}
	generation, err := closedProfileGeneration(s.current.Snapshot.Generation)
	if err != nil {
		return ProfileReceipt{}, err
	}
	now := s.config.clock().UTC()
	bound, err := s.verifiedMembershipLocked(raw, generation, now)
	if err != nil {
		return ProfileReceipt{}, errors.New("closed profile does not match accepted State")
	}
	profile := bound.profile
	stored, storedRaw, err := s.storage.LoadClosedProfile(generation)
	if err != nil {
		return ProfileReceipt{}, err
	}
	if stored == (durable.ClosedProfileState{}) {
		stored.Generation, stored.Epoch = generation, profile.Epoch
	}
	history, err := networkdomain.RestoreProfileHistory(stored.Generation, stored.Epoch, stored.Accepted, stored.Conflict)
	if err != nil {
		return ProfileReceipt{}, err
	}
	decision, err := history.Consider(profileBinding(profile))
	if err != nil {
		return ProfileReceipt{}, err
	}
	if decision.NeedsCommit() {
		s.invalidateRuntime()
		body := raw
		if decision.Conflicted() {
			body = storedRaw
		}
		stored.Accepted, stored.Conflict = decision.AcceptedDigest(), decision.ConflictDigest()
		if err := commit(stored, body); err != nil {
			if decision.Conflicted() {
				s.terminalErr = fmt.Errorf("persist closed profile conflict: %w", err)
				s.retireStateLocked()
			} else if errors.Is(err, durable.ErrClosedProfileStateSyncUncertain) {
				s.terminalErr = fmt.Errorf("closed profile publication is uncertain: %w", err)
				s.retireStateLocked()
			}
			return ProfileReceipt{}, err
		}
	}
	if decision.Conflicted() {
		return ProfileReceipt{}, errors.New("closed profile has a durable conflict")
	}
	return ProfileReceipt{Generation: profile.StateGeneration, EpochDigest: profile.EpochDigest, Digest: profile.Digest, Epoch: profile.Epoch}, nil
}

// verifiedMembershipLocked binds exact signed bytes to the original immutable
// Epoch decision. Callers still observe disk and trusted time on every frame.
func (s *State) verifiedMembershipLocked(raw []byte, generation [32]byte, now time.Time) (membership, error) {
	context := closedprofile.Context{
		StateGeneration: generation, NetworkID: s.current.Snapshot.NetworkID,
		EpochDigest: s.current.Snapshot.Digest, Epoch: s.current.Snapshot.Epoch,
		Authority: s.config.closedProfileAuthority, Now: now,
	}
	if len(context.Authority) != ed25519.PublicKeySize {
		return membership{}, errors.New("closed profile authority unavailable")
	}
	var authority [32]byte
	copy(authority[:], context.Authority)
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	p := s.verifiedProfile
	if p != nil && p.decision == s.current && p.authority == authority && bytes.Equal(p.raw, raw) {
		profile := p.bound.profile
		if profile.StateGeneration != generation || profile.NetworkID != context.NetworkID ||
			profile.EpochDigest != context.EpochDigest || profile.Epoch != context.Epoch ||
			now.Before(profile.NotBefore) || !now.Before(profile.NotAfter) {
			return membership{}, errors.New("closed profile validity is unavailable")
		}
		return p.bound, nil
	}
	profile, err := closedprofile.Verify(raw, context)
	if err != nil {
		return membership{}, err
	}
	bound, err := bindAcceptedMembership(s.current, profile)
	if err == nil {
		s.verifiedProfile = &profileVerification{decision: s.current, authority: authority, raw: bytes.Clone(raw), bound: bound}
	}
	return bound, err
}

func closedProfileGeneration(encoded string) ([32]byte, error) {
	generation, ok := hex32.Decode(encoded)
	if !ok {
		return [32]byte{}, errors.New("state generation is invalid")
	}
	return generation, nil
}

// stageSourceProfile runs under the State lock after Epoch selection. Only
// the current-generation pointer makes this profile visible. Stage the
// generation before its profile so a crash never leaves an orphan profile.
func (s *State) stageSourceProfile(tip *epoch.Decision, offers [][]byte, now time.Time) error {
	base := s.current
	if base == nil {
		return errors.New("closed profile has no retained predecessor")
	}
	oldRecord, oldRaw, err := s.storage.LoadClosedProfile(base.Header.Digest)
	if err != nil {
		return err
	}
	if len(oldRaw) == 0 && len(offers) == 0 {
		return nil
	}
	if oldRecord.Conflict != [32]byte{} || len(oldRaw) == 0 {
		return errors.New("retained closed profile unavailable")
	}
	context := func(d *epoch.Decision) closedprofile.Context {
		return closedprofile.Context{StateGeneration: d.Header.Digest, NetworkID: d.Header.NetworkID, EpochDigest: d.Header.Digest, Epoch: d.Header.Number, Authority: s.config.closedProfileAuthority, Now: now}
	}
	oldProfile, err := closedprofile.VerifyForHistory(oldRaw, context(base))
	if err != nil || oldProfile.Digest != oldRecord.Accepted {
		return errors.New("retained closed profile cannot authenticate history")
	}
	oldMembership, err := bindAcceptedMembership(base, oldProfile)
	if err != nil {
		return err
	}
	record, chosen, err := s.storage.LoadClosedProfile(tip.Header.Digest)
	if err != nil {
		return err
	}
	if record.Conflict != [32]byte{} {
		return errors.New("successor closed profile conflicted")
	}
	history, err := networkdomain.RestoreProfileHistory(tip.Header.Digest, tip.Header.Number, record.Accepted, record.Conflict)
	if err != nil {
		return err
	}
	var compatible bool
	var selectedProfile closedprofile.Profile
	// Include a previously staged profile in the same decision on exact retry.
	if len(chosen) > 0 {
		offers = append([][]byte{chosen}, offers...)
	}
	for _, raw := range offers {
		profile, err := closedprofile.Verify(raw, context(tip))
		if err != nil {
			continue
		}
		members, err := bindAcceptedMembership(tip, profile)
		if err != nil {
			continue
		}
		decision, err := history.Consider(profileBinding(profile))
		if err != nil {
			return err
		}
		if record.Accepted == [32]byte{} {
			chosen = raw
		}
		record = durable.ClosedProfileState{Generation: tip.Header.Digest, Epoch: tip.Header.Number, Accepted: decision.AcceptedDigest(), Conflict: decision.ConflictDigest()}
		if decision.Conflicted() {
			break
		}
		compatible = sameRecoveredDuties(oldMembership, members)
		selectedProfile = profile
		history, err = networkdomain.RestoreProfileHistory(record.Generation, record.Epoch, record.Accepted, record.Conflict)
		if err != nil {
			return err
		}
	}
	if record.Conflict == [32]byte{} && !compatible {
		return errors.New("current compatible signed profile missing")
	}
	if err := stageGeneration(s.storage, tip); err != nil {
		return err
	}
	if err := s.storage.CommitClosedProfile(record, chosen); err != nil {
		if errors.Is(err, durable.ErrClosedProfileStateSyncUncertain) || record.Conflict != [32]byte{} {
			s.terminalErr = err
			s.retireStateLocked()
		}
		return err
	}
	if record.Conflict != [32]byte{} {
		return errors.New("successor closed profile conflicted")
	}
	if s.config.permitWork != nil {
		if err := s.config.permitWork(); err != nil {
			return err
		}
	}
	confirmed, err := trustedNow(s.config, s.distribution)
	if err != nil || confirmed.Before(selectedProfile.NotBefore) || !confirmed.Before(selectedProfile.NotAfter) {
		return errors.Join(err, errors.New("recovered profile expired before publication"))
	}
	return nil
}

func sameRecoveredDuties(previous, next membership) bool {
	if previous.profile.PermissionSignerKey != next.profile.PermissionSignerKey || previous.profile.ScheduleSignerKey != next.profile.ScheduleSignerKey || previous.profile.AuthorizationNodeID != next.profile.AuthorizationNodeID || previous.profile.AuthorityKey != next.profile.AuthorityKey || previous.profile.IssuerNodeID != next.profile.IssuerNodeID {
		return false
	}
	old, members := previous.participants.Members(), next.participants.Members()
	if len(old) != len(members) {
		return false
	}
	for i, m := range members {
		p := old[i]
		if p.NodeID != m.NodeID || p.PublicKey != m.PublicKey || p.FamilyID != m.FamilyID || p.DutyGeneration != m.DutyGeneration || p.RoleDomain != m.RoleDomain || p.Subrole != m.Subrole || p.CarrierProfile != m.CarrierProfile {
			return false
		}
	}
	return true
}
