package state

import (
	"errors"
	"time"

	networkdomain "github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
)

// selectEpochHistory adapts authenticated documents and committed history to
// the domain. It performs no verification, persistence or winner selection.
// Candidates pass by pointer; a nil candidate contributes the same zero facts
// as the historical zero value. The selected decision is returned by pointer
// into the caller's candidate slice and is never mutated here.
func (s *State) selectEpochHistory(candidates []*epoch.Decision) (*epoch.Decision, networkdomain.EpochSelection, error) {
	facts := func(decision *epoch.Decision) networkdomain.EpochFacts {
		if decision == nil {
			return networkdomain.EpochFacts{}
		}
		header := decision.Header
		return networkdomain.EpochFacts{Network: header.NetworkID, Number: header.Number, Digest: header.Digest,
			Previous: header.Previous, ValidFrom: header.ValidFrom, ValidUntil: header.ValidUntil}
	}
	history, err := networkdomain.RestoreEpochHistory(facts(s.current), facts(s.pendingDecision), s.distribution.Conflicting)
	if err != nil {
		return nil, networkdomain.EpochSelection{}, err
	}
	inputs := make([]networkdomain.EpochFacts, len(candidates))
	for index := range candidates {
		inputs[index] = facts(candidates[index])
	}
	selection, err := history.Reconcile(inputs)
	if errors.Is(err, networkdomain.ErrConflictedHistory) {
		err = errPersistentStateConflict
	}
	if errors.Is(err, networkdomain.ErrPendingEpochConflict) {
		err = errPendingEpochConflict
	}
	if err != nil {
		return nil, selection, err
	}
	return candidates[selection.Index()], selection, nil
}

// Only an actual gap can become recoverable by requesting ancestry on the
// next wave. A wrong successor or signed conflict remains a refusal.
func (s *State) missedHistory(summary sourceWaveSummary, now time.Time, err error) bool {
	if summary.permanentFailure || summary.profileRequested || !s.expiredClosedEpoch(now) || !errors.Is(err, networkdomain.ErrEpochSequence) {
		return false
	}
	for _, d := range summary.valid {
		if d.Header.Number > s.current.Header.Number+1 {
			return true
		}
	}
	return false
}

func isEpochHistoryConflict(err error) bool {
	return errors.Is(err, networkdomain.ErrEpochConflict) || errors.Is(err, errPendingEpochConflict) || errors.Is(err, errPersistentStateConflict)
}

// Offline activation uses the corroborated lower bound for the opening and
// the confirmed observation for expiry.
func offlineEpochPending(selection networkdomain.EpochSelection, opening, confirmed, until time.Time) (bool, error) {
	if !confirmed.Before(until) {
		return false, networkdomain.ErrEpochExpired
	}
	disposition, err := selection.DispositionAt(opening)
	if disposition == networkdomain.EpochDeferred {
		return false, errOfflineEpochNotCurrent
	}
	return disposition == networkdomain.EpochPending, err
}

func (s *State) publishSelectedEpoch(selection networkdomain.EpochSelection, now time.Time, selected *epoch.Decision, summary sourceWaveSummary, publication *sourcePublication) (Snapshot, error) {
	disposition, err := selection.DispositionAt(now)
	if err != nil {
		if commitErr := s.commitSourceFailure(now, summary.outcomes, summary.observedEpochs, summary.observedDigests); commitErr != nil {
			return Snapshot{}, commitErr
		}
		return Snapshot{}, errors.Join(errRefreshUnavailable, errors.New("selected Epoch expired before source wave completed"), err)
	}
	switch disposition {
	case networkdomain.EpochDeferred:
		return s.commitDeferredSourceWave(now, selected, summary)
	case networkdomain.EpochPending:
		return s.commitPendingSourceWave(now, selected, summary)
	default:
		return s.prepareSourceTip(now, selected, summary, publication)
	}
}

func (s *State) selectSourceHistory(summary sourceWaveSummary, results []sourceResult) (*epoch.Decision, networkdomain.EpochSelection, *sourceResult, error) {
	selected, selection, err := s.selectEpochHistory(summary.valid)
	if !errors.Is(err, networkdomain.ErrEpochSequence) {
		return selected, selection, nil, err
	}
	recovered, historyErr := s.recoveredSourceTip(results, summary)
	if recovered != nil || historyErr != nil {
		return nil, selection, recovered, historyErr
	}
	if summary.permanentFailure {
		return selected, selection, nil, err
	}
	for _, result := range results {
		if result.err == nil && !errors.Is(result.historyErr, errHistoryUnavailable) {
			return selected, selection, nil, err
		}
	}
	return nil, selection, nil, errHistoryUnavailable
}

// Keep one digest per signed height across both responses and retained
// decisions. Only a complete branch anchored at the retained current can win.
func (s *State) recoveredSourceTip(results []sourceResult, summary sourceWaveSummary) (*sourceResult, error) {
	if s.current == nil || len(summary.valid) == 0 {
		return nil, nil
	}
	known := map[uint64][32]byte{s.current.Header.Number: s.current.Header.Digest}
	if s.pendingDecision != nil {
		known[s.pendingDecision.Header.Number] = s.pendingDecision.Header.Digest
	}
	var tip *sourceResult
	for i := range results {
		r := &results[i]
		if r.err != nil {
			continue
		}
		for _, d := range append([]*epoch.Decision{&r.decision}, r.history...) {
			if prior, exists := known[d.Header.Number]; exists && prior != d.Header.Digest {
				return nil, networkdomain.ErrEpochConflict
			}
			known[d.Header.Number] = d.Header.Digest
		}
		if len(r.history) > 0 && r.historyErr == nil && (tip == nil || r.decision.Header.Number > tip.decision.Header.Number) {
			tip = r
		}
	}
	// Compare every signed parent against all known heights, independent of
	// which Source finished first, even if the full branch is unavailable.
	for i := range results {
		r := &results[i]
		if r.err != nil {
			continue
		}
		for _, d := range append([]*epoch.Decision{&r.decision}, r.history...) {
			if parent, ok := known[d.Header.Number-1]; ok && parent != d.Header.Previous {
				return nil, networkdomain.ErrEpochConflict
			}
		}
	}
	if tip == nil {
		return nil, nil
	}
	links := map[uint64][32]byte{s.current.Header.Number: s.current.Header.Digest, tip.decision.Header.Number: tip.decision.Header.Digest}
	child := &tip.decision
	for _, ancestor := range tip.history {
		if child.Header.Previous != ancestor.Header.Digest || child.Header.Number-1 != ancestor.Header.Number {
			return nil, networkdomain.ErrEpochSequence
		}
		links[ancestor.Header.Number] = ancestor.Header.Digest
		child = ancestor
	}
	if child.Header.Previous != s.current.Header.Digest || child.Header.Number-1 != s.current.Header.Number {
		return nil, networkdomain.ErrEpochSequence
	}
	for number, digest := range known {
		if links[number] != digest {
			return nil, networkdomain.ErrEpochSequence
		}
	}
	return tip, nil
}
