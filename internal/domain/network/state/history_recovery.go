package state

import (
	"time"

	"errors"
)

func (s *State) commitRecoveredTip(tip *sourceResult, summary sourceWaveSummary) (Snapshot, error) {
	currentTime := func() (time.Time, error) {
		if s.config.permitWork != nil {
			if err := s.config.permitWork(); err != nil {
				return time.Time{}, err
			}
		}
		now, err := trustedNow(s.config, s.distribution)
		if err != nil {
			return time.Time{}, err
		}
		if now.Before(tip.decision.Header.ValidFrom) || !now.Before(tip.decision.Header.ValidUntil) {
			return time.Time{}, errors.New("recovered Epoch outside validity")
		}
		return now, nil
	}
	for i := len(tip.history) - 1; i >= 0; i-- {
		if _, err := currentTime(); err != nil {
			return Snapshot{}, err
		}
		if err := stageGeneration(s.storage, tip.history[i]); err != nil {
			return Snapshot{}, err
		}
	}
	now, err := currentTime()
	if err != nil {
		return Snapshot{}, err
	}
	return s.commitSourceTip(now, &tip.decision, summary, s.pendingDecision != nil)
}
