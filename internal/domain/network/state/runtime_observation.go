package state

import (
	"errors"

	networkdomain "github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/closedprofile"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
)

// CurrentRuntime returns one authenticated, bounded Network observation.
// The configured PermitWork runs before State locks and durable authority I/O.
// Profile, generation, membership and trusted time share the same read lock;
// trusted time is sampled after the durable profile read. It grants no lease
// on future State, no token authority and no reservation. The caller reobserves
// at its operation's admission points, outside every State lock.
func (s *State) CurrentRuntime() (networkdomain.RuntimeView, error) {
	witness, err := s.CurrentRuntimeWitness()
	if err != nil {
		return networkdomain.RuntimeView{}, err
	}
	return witness.View(), nil
}

// CurrentRuntimeWitness performs the same complete observation and additionally
// retains its original local refusal projection for a later bounded handoff.
// Fresh observations remain mandatory; this does not lend authority or storage.
func (s *State) CurrentRuntimeWitness() (RuntimeWitness, error) {
	if s.config.permitWork != nil {
		if err := s.config.permitWork(); err != nil {
			s.invalidateRuntime()
			return RuntimeWitness{}, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	// The uncontended caller owns its read directly. Contended callers
	// retain their State read locks until their common result is ready.
	s.runtimeMu.Lock()
	if s.readingProfile {
		round := s.pendingRead
		if round == nil {
			round = &runtimeRound{done: make(chan struct{})}
			s.pendingRead = round
		}
		s.runtimeMu.Unlock()
		<-round.done
		return round.witness, round.err
	}
	s.readingProfile = true
	s.runtimeMu.Unlock()

	witness, err := s.readRuntimeLocked()
	s.runtimeMu.Lock()
	if s.pendingRead == nil {
		s.readingProfile = false
	} else {
		go s.readPendingRuntime()
	}
	s.runtimeMu.Unlock()
	return witness, err
}

type runtimeRound struct {
	done    chan struct{}
	witness RuntimeWitness
	err     error
}

// Each queued caller keeps the State read-locked while this worker observes
// the original files. Detaching a round before I/O keeps later arrivals out of
// its observation. The worker exits when there are no more callers to serve.
func (s *State) readPendingRuntime() {
	s.runtimeMu.Lock()
	for {
		round := s.pendingRead
		s.pendingRead = nil
		s.runtimeMu.Unlock()
		round.witness, round.err = s.readRuntimeLocked()
		s.runtimeMu.Lock()
		if s.pendingRead == nil {
			s.readingProfile = false
			s.runtimeMu.Unlock()
			close(round.done)
			return
		}
		close(round.done)
	}
}

func (s *State) readRuntimeLocked() (RuntimeWitness, error) {
	_, _, view, err := s.currentMembershipLocked(s.loadRuntimeProfile)
	if err != nil {
		s.invalidateRuntime()
		return RuntimeWitness{}, err
	}
	return s.witnessLocked(view), nil
}

// Only the active round may use these bytes. No returned RuntimeView or
// verified profile retains the storage; the next round starts after this one.
func (s *State) loadRuntimeProfile(generation [32]byte) (durable.ClosedProfileState, []byte, error) {
	if s.runtimeProfile == nil {
		s.runtimeProfile = make([]byte, closedprofile.MaxSize+1)
	}
	return s.storage.ReadClosedProfileForVerification(generation, s.runtimeProfile)
}

// closedRuntimeAvailableLocked requires s.mu and performs no time observation.
func (s *State) closedRuntimeAvailableLocked() error {
	if s.closed || s.current == nil || s.current.Snapshot.Profile != closedRouteProfile || s.distribution.Conflicting {
		return errors.New("closed profile is unavailable")
	}
	if err := errors.Join(s.automaticErr, s.terminalErr); err != nil {
		return err
	}
	if s.config.observe == nil {
		return errClockUncertain
	}
	return nil
}

// currentMembershipLocked requires s.mu. Loading is explicit so failure and
// expiry at the durable read boundary can be tested without clock-call counts.
// It returns the observed view so the caller reuses a single observation rather
// than observing the same immutable state twice (audit NW-2).
func (s *State) currentMembershipLocked(load func([32]byte) (durable.ClosedProfileState, []byte, error)) (membership, networkdomain.TrustedTime, networkdomain.RuntimeView, error) {
	if err := s.closedRuntimeAvailableLocked(); err != nil {
		return membership{}, networkdomain.TrustedTime{}, networkdomain.RuntimeView{}, err
	}
	generation, err := closedProfileGeneration(s.current.Snapshot.Generation)
	if err != nil {
		return membership{}, networkdomain.TrustedTime{}, networkdomain.RuntimeView{}, err
	}
	stored, raw, err := load(generation)
	if err != nil || stored == (durable.ClosedProfileState{}) || stored.Conflict != [32]byte{} || stored.Epoch != s.current.Snapshot.Epoch {
		return membership{}, networkdomain.TrustedTime{}, networkdomain.RuntimeView{}, errors.New("closed profile is unavailable")
	}
	// Observe once after durable I/O, so a slow read cannot extend validity.
	observed, err := trustedObservation(s.config, s.distribution)
	if err != nil {
		return membership{}, networkdomain.TrustedTime{}, networkdomain.RuntimeView{}, err
	}
	now := observed.Instant()
	// If the new bytes exactly match the original authenticated profile,
	// compare its verified digest with the freshly read record.
	bound, err := s.verifiedMembershipLocked(raw, generation, now)
	if err != nil || bound.profile.Digest != stored.Accepted {
		return membership{}, networkdomain.TrustedTime{}, networkdomain.RuntimeView{}, errors.New("closed profile is unavailable")
	}
	view, err := bound.accepted.Observe(observed)
	if err != nil {
		return membership{}, networkdomain.TrustedTime{}, networkdomain.RuntimeView{}, err
	}
	return bound, observed, view, nil
}
