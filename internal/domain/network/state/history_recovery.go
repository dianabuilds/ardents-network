package state

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
)

// A Refresh owns this work until finishRefresh. Only immutable decisions and
// the journal revision cross a permit wait. Profile conflicts have a separate
// durable owner and do not advance the journal.
type sourcePublication struct {
	basis   publicationBasis
	tip     *epoch.Decision
	history []*epoch.Decision
	summary sourceWaveSummary
	profile *stagedSourceProfile
}

type publicationBasis struct {
	current, pending *epoch.Decision
	sequence         uint64
}

func (s *State) publicationBasis() publicationBasis {
	return publicationBasis{s.current, s.pendingDecision, s.distribution.Sequence}
}

// Apply one permitted effect. History is supplied newest first.
func (s *State) advancePublication(p *sourcePublication, refusal error) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Snapshot{}, errStateClosed
	}
	if refusal != nil {
		return Snapshot{}, refusal
	}
	if !s.refreshing || !s.distribution.CycleActive || s.distribution.Conflicting || s.publicationBasis() != p.basis {
		return Snapshot{}, errors.New("network state changed during Source publication")
	}
	if p.profile != nil {
		retained, _, err := s.storage.LoadClosedProfile(s.current.Header.Digest)
		if err != nil {
			return Snapshot{}, err
		}
		if retained.Conflict != [32]byte{} || retained.Accepted != p.profile.predecessor {
			return Snapshot{}, errors.New("retained closed profile changed before publication")
		}
	}
	now, err := trustedNow(s.config, s.distribution)
	if err != nil {
		return Snapshot{}, err
	}
	if now.Before(p.tip.Header.ValidFrom) || !now.Before(p.tip.Header.ValidUntil) {
		return Snapshot{}, errors.New("recovered Epoch outside validity")
	}
	if i := len(p.history) - 1; i >= 0 {
		err := stageGeneration(s.storage, p.history[i])
		p.history = p.history[:i]
		return Snapshot{}, err
	}
	tip := p.tip
	p.tip = nil
	if p.profile == nil {
		return s.prepareSourceTip(now, tip, p.summary, p)
	}
	if now.Before(p.profile.notBefore) || !now.Before(p.profile.notAfter) {
		return Snapshot{}, errors.New("recovered profile expired before publication")
	}
	return s.commitActiveSourceWave(now, tip, p.summary)
}
