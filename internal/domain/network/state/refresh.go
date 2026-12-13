package state

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	source2 "github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
)

type sourceResult struct {
	index            int
	slot             int
	decision         epoch.Decision
	history          []*epoch.Decision
	historyErr       error
	profile          []byte
	profileRequested bool
	observations     [4]byte
	err              error
}

var errStateClosed = errors.New("network state is closed")

var errSourceObjectMismatch = errors.New("source response object identity mismatch")

// sourceRetryAfter is returned only after a durable backoff has been read or
// committed. A joined storage or cleanup error must never authorize a retry.
type sourceRetryAfter time.Duration

func (sourceRetryAfter) Error() string { return "finite Source retry is in durable backoff" }
func (sourceRetryAfter) Unwrap() error { return errRefreshUnavailable }

// RefreshAtStartup waits for missing signed history on the original invocation.
// Every attempt goes through Refresh, including exposure and trusted-time checks.
func (s *State) RefreshAtStartup(ctx context.Context) (Snapshot, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		snapshot, err := s.Refresh(ctx)
		delay, ok := err.(sourceRetryAfter)
		if !ok {
			return snapshot, err
		}
		timer := time.NewTimer(time.Duration(delay))
		select {
		case <-ctx.Done():
			timer.Stop()
			return Snapshot{}, ctx.Err()
		case <-s.workContext.Done():
			timer.Stop()
			return Snapshot{}, errStateClosed
		case <-timer.C:
		}
	}
}

// Refresh waits for the complete two-source wave and accepts its highest valid state.
func (s *State) Refresh(ctx context.Context) (Snapshot, error) {
	defer measurement.Begin(runtimeevent.NetworkRefresh).End()

	if s.config.permitWork != nil {
		if err := s.config.permitWork(); err != nil {
			return Snapshot{}, err
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Snapshot{}, errStateClosed
	}
	if s.refreshing {
		s.mu.Unlock()
		return Snapshot{}, errRefreshActive
	}
	if !s.config.sourceInfo.Configured {
		s.mu.Unlock()
		return Snapshot{}, errors.New("finite source plan is not configured")
	}
	if s.distribution.Conflicting {
		s.mu.Unlock()
		return Snapshot{}, errors.New("network state has a persistent source conflict")
	}
	now, err := trustedNow(s.config, s.distribution)
	if err != nil {
		s.mu.Unlock()
		return Snapshot{}, err
	}
	if deferredSourceBackoff(s.distribution.NextAutomatic) {
		if err := s.startDeferredSourceBackoff(now); err != nil {
			s.mu.Unlock()
			return Snapshot{}, err
		}
		delay := time.Unix(s.distribution.NextAutomatic, 0).Sub(now)
		s.mu.Unlock()
		return Snapshot{}, sourceRetryAfter(delay)
	}
	if s.distribution.NextAutomatic > now.Unix() {
		delay := time.Unix(s.distribution.NextAutomatic, 0).Sub(now)
		s.mu.Unlock()
		return Snapshot{}, sourceRetryAfter(delay)
	}
	if err := s.rejectSourceCollisions(); err != nil {
		s.mu.Unlock()
		return Snapshot{}, err
	}
	if err := s.checkSourceExposureCapacity(); err != nil {
		s.mu.Unlock()
		return Snapshot{}, err
	}
	s.refreshing = true
	s.work.Add(1)
	defer s.work.Done()
	current := s.current
	order, deadline, err := s.startSourceWave(now)
	s.mu.Unlock()
	if err != nil {
		return Snapshot{}, errors.Join(err, s.finishRefresh())
	}

	waveContext, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	stopOwnedCancellation := context.AfterFunc(s.workContext, cancel)
	defer stopOwnedCancellation()
	results := make(chan sourceResult, 2)
	observed := make([]sourceResult, 0, 2)
	launched := 0
	for _, index := range order {
		started, outcome, beginErr := s.beginLatestAttempt(index)
		if beginErr != nil {
			observed = append(observed, failedSourceResult(index, index, [4]byte{}, beginErr))
			continue
		}
		if !started {
			observations := [4]byte{}
			observations[index] = outcome
			observed = append(observed, sourceResult{index: index, observations: observations, err: errors.New("durable LATEST attempt was not repeated")})
			continue
		}
		launched++
		go func(sourceIndex int) {
			results <- s.fetchAndVerify(waveContext, sourceIndex, current)
		}(index)
	}
	for range launched {
		observed = append(observed, <-results)
	}
	snapshot, err := s.completeSourceWave(now, current, observed)
	if err == nil && s.initialRefreshDone != nil {
		select {
		case <-s.initialRefreshDone:
		default:
			// A partial Source success can otherwise mask caller cancellation.
			// The installed caller must receive that cancellation before the
			// initial wave can enable periodic work.
			if cancelErr := ctx.Err(); cancelErr != nil {
				return Snapshot{}, cancelErr
			}
			s.initialRefreshOnce.Do(func() { close(s.initialRefreshDone) })
		}
	}
	return snapshot, err
}

func (s *State) fetchAndVerify(ctx context.Context, index int, current *epoch.Decision) sourceResult {
	defer measurement.Begin(runtimeevent.NetworkFetch).End()

	observations := [4]byte{}
	resultIndex, outcomeIndex := index, index
	operation := "latest"
	if current != nil && s.config.acceptedProfile == closedRouteProfile && !s.config.clock().Before(current.Header.ValidUntil) {
		operation = "latest-profile"
	}
	response, err := s.fetchSource(ctx, index, source2.Message{
		Operation: operation, NetworkDigest: source2.NetworkDigest(s.config.networkID),
		MaterialIndex: s.config.sourceInfo.MaterialIndex,
	})
	if err != nil && response.ObjectDigest != [32]byte{} {
		observations[index] = classifySourceOutcome(err)
		fallback := 1 - index
		if startErr := s.beginDigestAttempt(fallback, response.ObjectDigest); startErr != nil {
			return failedSourceResult(index, outcomeIndex, observations, startErr)
		}
		requestedDigest := response.ObjectDigest
		resultIndex, outcomeIndex = fallback, journal.ByDigestSlot(fallback)
		response, err = s.fetchSource(ctx, fallback, source2.Message{
			Operation: "by-digest", NetworkDigest: source2.NetworkDigest(s.config.networkID), ObjectDigest: response.ObjectDigest,
			MaterialIndex: s.config.sourceInfo.MaterialIndex,
		})
		if terminalErr := s.finishDigestAttempt(fallback, err == nil); terminalErr != nil {
			return failedSourceResult(resultIndex, outcomeIndex, observations, terminalErr)
		}
		if err == nil {
			err = validateByDigestResponse(requestedDigest, response.ObjectDigest)
		}
	}
	if err != nil {
		return failedSourceResult(resultIndex, outcomeIndex, observations, err)
	}
	payload := response.Payload
	var profile []byte
	if operation == "latest-profile" && outcomeIndex == index {
		payload, profile, err = source2.SplitProfile(payload)
		if err != nil {
			return failedSourceResult(resultIndex, outcomeIndex, observations, err)
		}
	}
	bundle, err := source2.DecodeBundle(payload)
	if err != nil {
		return failedSourceResult(resultIndex, outcomeIndex, observations, err)
	}
	decision, err := s.verifySourceBundle(bundle, current)
	if err != nil {
		return failedSourceResult(resultIndex, outcomeIndex, observations, err)
	}
	if err := s.rejectDecisionSourceCollisions(&decision); err != nil {
		return failedSourceResult(resultIndex, outcomeIndex, observations, err)
	}
	if response.ObjectDigest != decision.Header.Digest {
		return failedSourceResult(resultIndex, outcomeIndex, observations,
			fmt.Errorf("%w: source header digest disagrees with its authenticated Epoch", errSourceObjectMismatch))
	}
	observations[outcomeIndex] = journal.OutcomeValid
	result := sourceResult{profileRequested: operation == "latest-profile", profile: profile, index: resultIndex, slot: outcomeIndex, decision: decision, observations: observations}
	if s.config.acceptedProfile == closedRouteProfile && current != nil && !s.config.clock().Before(current.Header.ValidUntil) && outcomeIndex == index {
		s.collectEpochHistory(ctx, index, current, &result)
	}
	return result
}

func validateByDigestResponse(requested, returned [32]byte) error {
	if requested != returned {
		return fmt.Errorf("%w: BY_DIGEST source returned a different object", errSourceObjectMismatch)
	}
	return nil
}

func failedSourceResult(index, outcomeIndex int, observations [4]byte, err error) sourceResult {
	observations[outcomeIndex] = classifySourceOutcome(err)
	return sourceResult{index: index, slot: outcomeIndex, observations: observations, err: err}
}

func (s *State) fetchSource(ctx context.Context, index int, request source2.Message) (source2.Message, error) {
	response, err := s.config.fetchSourceOperation(ctx, index, request)
	if err != nil {
		return response, err
	}
	if response.Status != "ok" {
		return response, sourceStatusError(response.Status)
	}
	return response, nil
}

func (s *State) finishRefresh() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.refreshing = false }()
	if s.closed || s.terminalErr != nil {
		return nil
	}
	return s.releaseSourceWaveLocked()
}
