package state

import (
	"context"
	"errors"
	"time"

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
	return s.CurrentRuntimeContext(context.Background())
}

// CurrentRuntimeContext lets a caller withdraw from a queued observation.
// Once admitted to a physical read, it joins that read and receives its result.
func (s *State) CurrentRuntimeContext(ctx context.Context) (networkdomain.RuntimeView, error) {
	witness, err := s.currentRuntimeWitness(ctx)
	if err != nil {
		return networkdomain.RuntimeView{}, err
	}
	return witness.View(), nil
}

// CurrentRuntimeWitness performs the same complete observation and additionally
// retains its original local refusal projection for a later bounded handoff.
// Fresh observations remain mandatory; this does not lend authority or storage.
func (s *State) CurrentRuntimeWitness() (RuntimeWitness, error) {
	return s.currentRuntimeWitness(context.Background())
}

func (s *State) currentRuntimeWitness(ctx context.Context) (RuntimeWitness, error) {
	if ctx == nil {
		return RuntimeWitness{}, errors.New("missing Network observation context")
	}
	if s.config.permitWork != nil {
		if err := s.config.permitWork(); err != nil {
			s.invalidateRuntime()
			return RuntimeWitness{}, err
		}
	}
	done := ctx.Done()
	if !s.mu.lockObservation(done) {
		return RuntimeWitness{}, ctx.Err()
	}
	defer s.mu.RUnlock()
	// The uncontended caller owns its read directly. Every admitted caller
	// holds this read lock through the physical observation.
	s.runtimeMu.Lock()
	select {
	case <-done:
		s.runtimeMu.Unlock()
		return RuntimeWitness{}, ctx.Err()
	default:
	}
	if s.readingProfile {
		round := s.pendingRead
		if round == nil {
			round = s.spareRead
			s.spareRead = nil
			if round == nil {
				round = new(runtimeRound)
			}
			round.done = make(chan struct{})
			s.pendingRead = round
		}
		round.waiters++
		s.runtimeMu.Unlock()
		select {
		case <-done:
			s.runtimeMu.Lock()
			if s.pendingRead == round {
				round.waiters--
				if round.waiters == 0 {
					s.pendingRead = nil
					s.recycleRuntimeRoundLocked(round)
				}
				s.runtimeMu.Unlock()
				return RuntimeWitness{}, ctx.Err()
			}
			s.runtimeMu.Unlock()
			// Admission won. Our State read lock still protects the worker.
			<-round.done
		case <-round.done:
		}
		witness, err := round.witness, round.err
		s.runtimeMu.Lock()
		round.waiters--
		if round.waiters == 0 {
			s.recycleRuntimeRoundLocked(round)
		}
		s.runtimeMu.Unlock()
		return witness, err
	}
	s.readingProfile = true
	s.runtimeMu.Unlock()

	witness, err := s.readRuntimeLocked()
	if round := s.nextRuntimeRound(); round != nil {
		go s.readPendingRuntime(round)
	}
	return witness, err
}

type runtimeRound struct {
	waiters int // runtimeMu, until every original waiter has left
	done    chan struct{}
	witness RuntimeWitness
	err     error
}

// Either the last pending caller withdrew or the round completed and
// its last admitted caller copied the result. Keep only one empty spare.
func (s *State) recycleRuntimeRoundLocked(round *runtimeRound) {
	if s.spareRead == nil {
		*round = runtimeRound{}
		s.spareRead = round
	}
}

// Detachment admits exactly the remaining waiters and seals their round to
// later arrivals. Withdrawal compares the same pointer under the same lock.
func (s *State) nextRuntimeRound() *runtimeRound {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	next := s.pendingRead
	s.pendingRead = nil
	s.readingProfile = next != nil
	return next
}

// The admitted callers' State read locks protect each successive observation.
func (s *State) readPendingRuntime(round *runtimeRound) {
	for round != nil {
		round.witness, round.err = s.readRuntimeLocked()
		next := s.nextRuntimeRound()
		close(round.done)
		round = next
	}
}

func (s *State) readRuntimeLocked() (RuntimeWitness, error) {
	view, err := s.runtimeViewLocked(s.loadRuntimeProfile)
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

// Capture the local origin before sampling the two clock inputs. Their
// observation and profile verification both consume the remaining lifetime.
type sampledRuntimeView struct {
	networkdomain.RuntimeView
	localOrigin time.Time
}

// checkLocal can only refuse. The host calendar contributes elapsed time
// across sleep when the monotonic clock pauses. Its absolute date has no
// relationship to the observed Network instant.
func (view sampledRuntimeView) checkLocal(local time.Time) error {
	if view.localOrigin.IsZero() || local.Before(view.localOrigin) {
		return errClockUncertain
	}
	elapsed := max(local.Sub(view.localOrigin), local.UTC().Sub(view.localOrigin.UTC()))
	return view.Check(view.ObservedAt().Add(elapsed))
}

// runtimeViewLocked requires s.mu. The explicit loader lets tests exercise
// failure and expiry at the durable read boundary.
func (s *State) runtimeViewLocked(load func([32]byte) (durable.ClosedProfileState, []byte, error)) (sampledRuntimeView, error) {
	if err := s.closedRuntimeAvailableLocked(); err != nil {
		return sampledRuntimeView{}, err
	}
	generation, err := closedProfileGeneration(s.current.Snapshot.Generation)
	if err != nil {
		return sampledRuntimeView{}, err
	}
	stored, raw, err := load(generation)
	if err != nil || stored == (durable.ClosedProfileState{}) || stored.Conflict != [32]byte{} || stored.Epoch != s.current.Snapshot.Epoch {
		return sampledRuntimeView{}, errors.New("closed profile is unavailable")
	}
	// Observe once after durable I/O, so a slow read cannot extend validity.
	origin := time.Now()
	observed, err := trustedObservation(s.config, s.distribution)
	if err != nil {
		return sampledRuntimeView{}, err
	}
	now := observed.Instant()
	// If the new bytes exactly match the original authenticated profile,
	// compare its verified digest with the freshly read record.
	bound, err := s.verifiedMembershipLocked(raw, generation, now)
	if err != nil || bound.profile.Digest != stored.Accepted {
		return sampledRuntimeView{}, errors.New("closed profile is unavailable")
	}
	return bound.sampleRuntime(observed, origin)
}

// sampleRuntime checks the exact Epoch and profile together, including
// local elapsed time spent obtaining the confirming observation.
func (bound *membership) sampleRuntime(observed networkdomain.TrustedTime, origin time.Time) (sampledRuntimeView, error) {
	view, err := bound.accepted.Observe(observed)
	if err != nil {
		return sampledRuntimeView{}, err
	}
	sampled := sampledRuntimeView{RuntimeView: view, localOrigin: origin}
	if err := sampled.checkLocal(time.Now()); err != nil {
		return sampledRuntimeView{}, err
	}
	return sampled, nil
}
