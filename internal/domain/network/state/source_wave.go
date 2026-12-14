package state

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
)

func (s *State) startSourceWave(now time.Time) ([2]int, time.Time, error) {
	seed := s.config.sourceInfo.OrderSeed
	if !s.distribution.CycleActive && seed == [32]byte{} {
		if _, err := rand.Read(seed[:]); err != nil {
			return [2]int{}, time.Time{}, fmt.Errorf("draw source order: %w", err)
		}
	}
	state, expired, err := proposeSourceCycle(s.distribution, now, seed)
	if err != nil {
		return [2]int{}, time.Time{}, err
	}
	order := [2]int{int(state.SourceOrder[0]), int(state.SourceOrder[1])}
	if state.Sequence != s.distribution.Sequence {
		if err := s.commitDistribution(state); err != nil {
			return order, time.Time{}, err
		}
	}
	if expired {
		return [2]int{}, time.Time{}, fmt.Errorf("%w: durable source cycle reached its recorded deadline", errRefreshUnavailable)
	}
	deadline := time.Unix(state.CycleDeadline, 0)
	if err := s.holdSourceExposures(deadline); err != nil {
		return order, time.Time{}, err
	}
	return order, deadline, nil
}
func (s *State) completeSourceWave(started time.Time, base *epoch.Decision, results []sourceResult) (Snapshot, error) {
	return s.completeSourceWaveWithConflictCommit(started, base, results, s.storage.CommitControl)
}

func (s *State) completeSourceWaveWithConflictCommit(started time.Time, base *epoch.Decision, results []sourceResult, commit func(string, []byte) error) (snapshot Snapshot, resultErr error) {
	defer func() {
		if err := s.finishRefresh(); err != nil {
			resultErr = errors.Join(resultErr, err)
		}
	}()
	var publication sourcePublication
	snapshot, resultErr = s.prepareSourceWave(started, base, results, commit, &publication)
	for resultErr == nil && publication.tip != nil {
		var refusal error
		if permit := s.config.permitWork; permit != nil {
			refusal = permit()
		}
		snapshot, resultErr = s.advancePublication(&publication, refusal)
	}
	return snapshot, resultErr
}

func (s *State) prepareSourceWave(started time.Time, base *epoch.Decision, results []sourceResult, commit func(string, []byte) error, publication *sourcePublication) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Snapshot{}, errStateClosed
	}
	if !sameGeneration(s.current, base) {
		return Snapshot{}, errors.New("network state changed during the finite source wave")
	}
	summary := summarizeSourceWave(s.distribution, results)
	summary.profileRequested = s.expiredClosedEpoch(started)
	if summary.collisionErr != nil {
		if err := s.recordSourceConflictWithControl(started, summary.outcomes, summary.observedEpochs, summary.observedDigests, commit); err != nil {
			return Snapshot{}, err
		}
		return Snapshot{}, summary.collisionErr
	}
	selected, selection, recovered, selectionErr := s.selectSourceHistory(summary, results)
	if recovered != nil {
		*publication = sourcePublication{basis: s.publicationBasis(), tip: &recovered.decision, history: recovered.history, summary: summary}
		return Snapshot{}, nil
	}
	if len(summary.valid) > 0 && selectionErr != nil {
		if isEpochHistoryConflict(selectionErr) {
			if err := s.recordSourceConflictWithControl(started, summary.outcomes, summary.observedEpochs, summary.observedDigests, commit); err != nil {
				return Snapshot{}, err
			}
			return Snapshot{}, selectionErr
		}
		// An authenticated but unselectable chain is a failed wave, not an
		// interrupted contact. Retain each observation and the ordinary retry
		// backoff before returning the original selection error.
		now, clockErr := trustedNow(s.config, s.distribution)
		state := s.distribution
		state.ObservedEpochs, state.ObservedDigests = summary.observedEpochs, summary.observedDigests
		if err := finishWaveStateWithRejection(&state, now, summary.outcomes, true, clockErr != nil); err != nil {
			return Snapshot{}, errors.Join(errRejectedSourceWave, selectionErr, clockErr, err)
		}
		commitErr := s.commitDistributionWithControl(state, commit)
		if clockErr == nil && commitErr == nil && (selectionErr == errHistoryUnavailable || s.missedHistory(summary, now, selectionErr)) {
			return Snapshot{}, sourceRetryAfter(time.Unix(state.NextAutomatic, 0).Sub(now))
		}
		return Snapshot{}, errors.Join(errRejectedSourceWave, selectionErr, clockErr, commitErr)
	}
	now, err := trustedNow(s.config, s.distribution)
	if err != nil {
		return Snapshot{}, err
	}
	if len(summary.valid) == 0 {
		if err := s.commitSourceFailure(now, summary.outcomes, summary.observedEpochs, summary.observedDigests); err != nil {
			return Snapshot{}, err
		}
		failures := []error{errRefreshUnavailable, errors.New("finite source wave produced no valid state")}
		temporary := len(results) == 2 && s.expiredClosedEpoch(now) && !summary.permanentFailure
		for _, result := range results {
			if result.err != nil {
				failures = append(failures, fmt.Errorf("source %d: %w", result.index+1, result.err))
			}
		}
		if temporary {
			return Snapshot{}, sourceRetryAfter(time.Unix(s.distribution.NextAutomatic, 0).Sub(now))
		}
		return Snapshot{}, errors.Join(failures...)
	}
	return s.publishSelectedEpoch(selection, now, selected, summary, publication)
}

func (s *State) recordSourceConflictWithControl(now time.Time, outcomes [4]byte, epochs [4]uint64, digests [4][32]byte, commit func(string, []byte) error) error {
	state := s.distribution
	state.ObservedEpochs, state.ObservedDigests = epochs, digests
	if err := finishWaveState(&state, now, outcomes); err != nil {
		return err
	}
	state.Conflicting = true
	return s.commitDistributionWithControl(state, commit)
}

func sameGeneration(current, base *epoch.Decision) bool {
	if current == nil || base == nil {
		return current == nil && base == nil
	}
	return current.Snapshot.Generation == base.Snapshot.Generation && current.Snapshot.Digest == base.Snapshot.Digest
}

func (s *State) commitSourceFailure(now time.Time, outcomes [4]byte, epochs [4]uint64, digests [4][32]byte) error {
	state := s.distribution
	state.ObservedEpochs, state.ObservedDigests = epochs, digests
	if err := finishWaveState(&state, now, outcomes); err != nil {
		return err
	}
	return s.commitDistribution(state)
}

type sourceWaveSummary struct {
	valid            []*epoch.Decision
	outcomes         [4]byte
	observedEpochs   [4]uint64
	observedDigests  [4][32]byte
	collisionErr     error
	profiles         map[[32]byte][][]byte
	profileRequested bool
	permanentFailure bool
}

func summarizeSourceWave(state journal.Record, results []sourceResult) sourceWaveSummary {
	// Start from the same durable cycle: a consumed selector has no new result
	// on resume, but its recorded outcome and evidence still belong to this wave.
	summary := sourceWaveSummary{valid: make([]*epoch.Decision, 0, 2), outcomes: state.Outcomes,
		observedEpochs: state.ObservedEpochs, observedDigests: state.ObservedDigests}
	for index := range results {
		// The wave owns its results until completion; valid decisions pass by
		// pointer into selection and commit without copying the 9.5KiB value.
		result := &results[index]
		for slot, outcome := range result.observations {
			if outcome != 0 {
				summary.outcomes[slot] = outcome
			}
		}
		if errors.Is(result.historyErr, errSourceRoleCollision) {
			summary.collisionErr = result.historyErr
		}
		if errors.Is(result.err, errSourceRoleCollision) && summary.collisionErr == nil {
			summary.collisionErr = result.err
		}
		if result.err != nil && !temporarySourceContact(result.err) {
			summary.permanentFailure = true
		}
		if result.err == nil {
			if len(result.profile) > 0 {
				if summary.profiles == nil {
					summary.profiles = make(map[[32]byte][][]byte)
				}
				digest := result.decision.Header.Digest
				summary.profiles[digest] = append(summary.profiles[digest], result.profile)
			}
			summary.valid = append(summary.valid, &result.decision)
			summary.observedEpochs[result.slot] = result.decision.Header.Number
			summary.observedDigests[result.slot] = result.decision.Header.Digest
		}
	}
	return summary
}

func (s *State) commitDeferredSourceWave(now time.Time, selected *epoch.Decision, summary sourceWaveSummary) (Snapshot, error) {
	if selected == nil {
		// Preserve the historical zero-value ValidFrom bound.
		selected = &epoch.Decision{}
	}
	// A pending generation requires an active predecessor on reopen. Keep
	// authenticated Source observations, but do not stage a future genesis.
	state := s.distribution
	state.ObservedEpochs, state.ObservedDigests = summary.observedEpochs, summary.observedDigests
	if err := finishWaveState(&state, now, summary.outcomes); err != nil {
		return Snapshot{}, err
	}
	state.NextAutomatic = max(state.NextAutomatic, selected.Header.ValidFrom.Unix())
	if err := s.commitDistribution(state); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{}, errors.Join(errRefreshUnavailable, errors.New("genesis Epoch is not yet current"))

}

func (s *State) commitPendingSourceWave(now time.Time, selected *epoch.Decision, summary sourceWaveSummary) (Snapshot, error) {
	state := s.distribution
	state.ObservedEpochs, state.ObservedDigests = summary.observedEpochs, summary.observedDigests
	if err := finishWaveState(&state, now, summary.outcomes); err != nil {
		return Snapshot{}, err
	}
	if err := s.commitPendingDecision(selected, state); err != nil {
		return Snapshot{}, err
	}
	return s.snapshotWithDistribution(now), nil
}

func (s *State) prepareSourceTip(now time.Time, selected *epoch.Decision, summary sourceWaveSummary, publication *sourcePublication) (Snapshot, error) {
	if summary.profileRequested || s.expiredClosedEpoch(now) {
		profile, err := s.stageSourceProfile(selected, summary.profiles[selected.Header.Digest], now)
		if err != nil {
			rejected := s.distribution
			rejected.ObservedEpochs, rejected.ObservedDigests = summary.observedEpochs, summary.observedDigests
			if endErr := finishWaveStateWithRejection(&rejected, now, summary.outcomes, true, false); endErr != nil {
				return Snapshot{}, errors.Join(err, endErr)
			}
			commitErr := s.commitDistribution(rejected)
			if commitErr == nil && !summary.profileRequested && !summary.permanentFailure && err == errMissingSourceProfile {
				return Snapshot{}, sourceRetryAfter(time.Unix(rejected.NextAutomatic, 0).Sub(now))
			}
			return Snapshot{}, errors.Join(err, commitErr)
		}

		if profile != nil {
			*publication = sourcePublication{basis: s.publicationBasis(), tip: selected, summary: summary, profile: profile}
			return Snapshot{}, nil
		}
	}
	return s.commitActiveSourceWave(now, selected, summary)
}

func (s *State) commitActiveSourceWave(now time.Time, selected *epoch.Decision, summary sourceWaveSummary) (Snapshot, error) {
	if selected == nil {
		selected = &epoch.Decision{}
	}
	// Reconciliation proved any retained pending decision is on the selected chain.
	consumesPending := s.pendingDecision != nil && selected.Header.Number >= s.pendingDecision.Header.Number
	state := s.distribution
	state.ObservedEpochs, state.ObservedDigests = summary.observedEpochs, summary.observedDigests
	if err := finishWaveState(&state, now, summary.outcomes); err != nil {
		return Snapshot{}, err
	}
	state.EpochFloor, state.EpochDigest = selected.Header.Number, selected.Header.Digest
	state.TrustedTimeFloor = max(state.TrustedTimeFloor, now.Unix())
	if consumesPending {
		state.PendingDigest, state.PendingValidFrom = [32]byte{}, 0
	}
	if s.current == nil || selected.Header.Digest != s.current.Snapshot.Digest {
		if err := s.commitActiveDecision(selected, state); err != nil {
			return Snapshot{}, err
		}
	} else if err := s.commitDistribution(state); err != nil {
		return Snapshot{}, err
	}
	if consumesPending {
		s.pendingDecision = nil
	}
	return s.snapshotWithDistribution(now), nil
}
