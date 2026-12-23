package state

import (
	"errors"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

// RuntimeWitness retains only the original State's local refusal boundary.
// It cannot replace fresh CurrentRuntime observations or authorize an effect.
// Its view remains an immutable observation; invalidation never changes facts.
type RuntimeWitness struct {
	view     sampledRuntimeView
	original *runtimeAdmission
}

type runtimeAdmission struct {
	profile network.ProfileBinding
	retired atomic.Bool
}

// View returns the full authenticated observation that created this witness.
func (w RuntimeWitness) View() network.RuntimeView { return w.view.RuntimeView }

// CheckCommit checks only the retained original identity and synchronous local
// refusal projection. It performs no I/O, callback or State-lock acquisition.
// Callers must independently perform their required fresh full observation.
func (w RuntimeWitness) CheckCommit(profile network.ProfileBinding) error {
	if w.original == nil || w.original.profile != profile || w.original.retired.Load() {
		return errors.New("original Network observation retired")
	}
	if err := w.view.checkLocal(time.Now()); err != nil {
		w.original.retired.Store(true)
		return err
	}
	return nil
}

// SameOriginal prevents a newly prepared physical resource from replacing the
// original logical operation's Network owner or its invalidation generation.
func (w RuntimeWitness) SameOriginal(other RuntimeWitness) bool {
	return w.original != nil && w.original == other.original
}

// Intake can reject an expired repeat before reaching confirmation.
// Only the original admission's authenticated window can retire it here.
// Malformed input alone has no effect on an existing handoff.
func (s *State) retireOutsideProfileWindow(now time.Time) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if a := s.runtimeAdmission; a != nil && (now.Before(a.profile.NotBefore) || !now.Before(a.profile.NotAfter)) {
		a.retired.Store(true)
		s.runtimeAdmission = nil
	}
}

// State admission mutex precedes runtimeMu. Readers may invalidate on a failed
// physical observation while holding a State read lock; no reverse edge exists.
func (s *State) invalidateRuntime() {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if s.runtimeAdmission != nil {
		s.runtimeAdmission.retired.Store(true)
		s.runtimeAdmission = nil
	}
}

func (s *State) witnessLocked(view sampledRuntimeView) RuntimeWitness {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	profile := view.ProfileBinding()
	if s.runtimeAdmission != nil && (s.runtimeAdmission.retired.Load() || s.runtimeAdmission.profile != profile) {
		s.runtimeAdmission.retired.Store(true)
		s.runtimeAdmission = nil
	}
	if s.runtimeAdmission == nil {
		s.runtimeAdmission = &runtimeAdmission{profile: profile}
	}
	return RuntimeWitness{view: view, original: s.runtimeAdmission}
}
