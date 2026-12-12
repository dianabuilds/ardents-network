package state

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	networkdomain "github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/closedprofile"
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
// Epoch decision. Callers borrow an immutable binding. Replacing the cached
// verification leaves prior readers' bindings intact.
func (s *State) verifiedMembershipLocked(raw []byte, generation [32]byte, now time.Time) (*membership, error) {
	context := closedprofile.Context{
		StateGeneration: generation, NetworkID: s.current.Snapshot.NetworkID,
		EpochDigest: s.current.Snapshot.Digest, Epoch: s.current.Snapshot.Epoch,
		Authority: s.config.closedProfileAuthority, Now: now,
	}
	if len(context.Authority) != ed25519.PublicKeySize {
		return nil, errors.New("closed profile authority unavailable")
	}
	var authority [32]byte
	copy(authority[:], context.Authority)
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	p := s.verifiedProfile
	if p != nil && p.decision == s.current && p.authority == authority && bytes.Equal(p.raw, raw) {
		profile := &p.bound.profile
		if profile.StateGeneration != generation || profile.NetworkID != context.NetworkID ||
			profile.EpochDigest != context.EpochDigest || profile.Epoch != context.Epoch ||
			now.Before(profile.NotBefore) || !now.Before(profile.NotAfter) {
			return nil, errors.New("closed profile validity is unavailable")
		}
		return &p.bound, nil
	}
	profile, err := closedprofile.Verify(raw, context)
	if err != nil {
		return nil, err
	}
	bound, err := bindAcceptedMembership(s.current, profile)
	if err != nil {
		return nil, err
	}
	s.verifiedProfile = &profileVerification{decision: s.current, authority: authority, raw: bytes.Clone(raw), bound: bound}
	return &s.verifiedProfile.bound, nil
}

func closedProfileGeneration(encoded string) ([32]byte, error) {
	generation, ok := hex32.Decode(encoded)
	if !ok {
		return [32]byte{}, errors.New("state generation is invalid")
	}
	return generation, nil
}
