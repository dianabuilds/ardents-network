package state

import (
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
)

// Refresh keeps exclusive wave ownership and its work reservation while the
// external owner decides. Return with mu held, even on refusal.
func (s *State) permitSourcePublicationLocked(tip *epoch.Decision, profile *stagedSourceProfile) (time.Time, error) {
	if permit := s.config.permitWork; permit != nil {
		base, pending, before := s.current, s.pendingDecision, s.distribution
		err := func() error {
			s.mu.Unlock()
			defer s.mu.Lock()
			return permit()
		}()
		if s.closed {
			return time.Time{}, errStateClosed
		}
		if err != nil {
			return time.Time{}, err
		}
		if !s.refreshing || !s.distribution.CycleActive || s.distribution.CycleID != before.CycleID ||
			s.distribution.Sequence != before.Sequence || s.distribution.Conflicting ||
			!sameGeneration(s.current, base) || !sameGeneration(s.pendingDecision, pending) ||
			s.distribution.PendingDigest != before.PendingDigest || s.distribution.PendingValidFrom != before.PendingValidFrom {
			return time.Time{}, errors.New("network state changed during Source publication")
		}
		if profile != nil {
			// AcceptClosedProfile can record a conflict without changing the Epoch journal.
			retained, _, err := s.storage.LoadClosedProfile(base.Header.Digest)
			if err != nil {
				return time.Time{}, err
			}
			if retained.Conflict != [32]byte{} || retained.Accepted != profile.predecessor {
				return time.Time{}, errors.New("retained closed profile changed before publication")
			}
		}
	}
	now, err := trustedNow(s.config, s.distribution)
	if err != nil {
		return time.Time{}, err
	}
	if now.Before(tip.Header.ValidFrom) || !now.Before(tip.Header.ValidUntil) {
		return time.Time{}, errors.New("recovered Epoch outside validity")
	}
	if profile != nil && (now.Before(profile.notBefore) || !now.Before(profile.notAfter)) {
		return time.Time{}, errors.New("recovered profile expired before publication")
	}
	return now, nil
}

func (s *State) commitRecoveredTip(tip *sourceResult, summary sourceWaveSummary) (Snapshot, error) {
	for i := len(tip.history) - 1; i >= 0; i-- {
		if _, err := s.permitSourcePublicationLocked(&tip.decision, nil); err != nil {
			return Snapshot{}, err
		}
		if err := stageGeneration(s.storage, tip.history[i]); err != nil {
			return Snapshot{}, err
		}
	}
	now, err := s.permitSourcePublicationLocked(&tip.decision, nil)
	if err != nil {
		return Snapshot{}, err
	}
	return s.commitSourceTip(now, &tip.decision, summary, s.pendingDecision != nil)
}
