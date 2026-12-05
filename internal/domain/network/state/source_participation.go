package state

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
)

var errSourceRoleCollision = errors.New("source role collides with a Candidate View member")

func (s *State) rejectSourceCollisions() error {
	for _, decision := range []*epoch.Decision{s.current, s.pendingDecision} {
		if decision != nil && sourceCollides(s.config.sourceInfo, decision) {
			return fmt.Errorf("%w: identity, family, or endpoint", errSourceRoleCollision)
		}
	}
	return nil
}

func (s *State) rejectDecisionSourceCollisions(decision *epoch.Decision) error {
	if sourceCollides(s.config.sourceInfo, decision) {
		return fmt.Errorf("%w: identity, family, or endpoint", errSourceRoleCollision)
	}
	return nil
}

// sourceCollides reads the decision without copying it. A nil decision keeps
// the zero-value outcome: an unverified decision has no Candidate to collide.
func sourceCollides(info source.Details, decision *epoch.Decision) bool {
	if !info.Configured || decision == nil {
		return false
	}
	for index := range info.Identities {
		if epochDecisionCollides(decision, info.Identities[index], info.Families[index], info.EndpointHandles[index]) {
			return true
		}
	}
	return false
}

func epochDecisionCollides(decision *epoch.Decision, identity [32]byte, family, endpoint string) bool {
	if decision == nil {
		return false
	}
	for _, candidate := range decision.Candidates {
		if candidate.NodeID == identity || candidate.KeyID == identity ||
			candidate.Family == family || candidate.Endpoint == endpoint {
			return true
		}
	}
	return false
}

func (s *State) holdSourceExposures(notAfter time.Time) error {
	return s.replaceSourceExposures(notAfter, "live")
}

func (s *State) replaceSourceExposures(notAfter time.Time, state string) error {
	return s.replaceSourceExposuresAt(notAfter, state, s.config.clock)
}

func (s *State) replaceSourceExposuresAt(notAfter time.Time, state string, clock func() time.Time) error {
	roles, err := duty.OpenOperation(context.Background(), duty.Config{Root: s.config.localRoles, Clock: clock, Create: !s.config.retainedHistory})
	if err != nil {
		return err
	}
	duties := make([]duty.Duty, len(s.config.sourceInfo.Identities))
	for index, identity := range s.config.sourceInfo.Identities {
		duties[index] = duty.Duty{Identity: identity,
			Family: sha256.Sum256([]byte(s.config.sourceInfo.Families[index])),
			Class:  "direct-source", State: state, NotAfter: notAfter}
	}
	if err := roles.Replace(sourceProducer("exposure", s.config.root), duties); err != nil {
		return errors.Join(fmt.Errorf("replace Source exposure: %w", err), roles.Close())
	}
	return roles.Close()
}

// The contact owner calls this only after both contacts have joined and the
// terminal wave state has been committed. The current and pending generations
// may outlive the journal deadline, so their exposure bound takes precedence.
func (s *State) releaseSourceWave() error {
	if !s.config.sourceInfo.Configured || s.distribution.CycleActive {
		return nil
	}
	return s.releaseJoinedSourceWave()
}

// Called under the State lock while the Refresh owner is still active.
func (s *State) releaseSourceWaveLocked() error {
	if err := s.releaseSourceWave(); err != nil {
		s.terminalErr = fmt.Errorf("release direct Source contact guard: %w", err)
		s.retireStateLocked()
		return s.terminalErr
	}
	return nil
}

func (s *State) releaseJoinedSourceWave() error {
	if !s.config.sourceInfo.Configured || s.distribution.CycleID == 0 {
		return nil
	}
	now, err := trustedNow(s.config, s.distribution)
	if err != nil {
		// Keep the existing live producer until a later trusted observation.
		return nil
	}
	return s.releaseJoinedSourceWaveAt(now)
}

func (s *State) releaseJoinedSourceWaveAt(now time.Time) error {
	clock := func() time.Time { return now }
	bound := s.sourceExposureBound()
	if bound.After(now) {
		return s.replaceSourceExposuresAt(bound, "exposed", clock)
	}
	roles, err := duty.OpenOperation(context.Background(), duty.Config{Root: s.config.localRoles, Clock: clock, Create: !s.config.retainedHistory})
	if err != nil {
		return err
	}
	return errors.Join(roles.Remove(sourceProducer("exposure", s.config.root)), roles.Close())
}

func (s *State) sourceExposureBound() time.Time {
	bound := time.Unix(s.distribution.CycleDeadline, 0)
	if s.distribution.CycleActive && s.distribution.Attempts == [4]byte{} {
		// A crash between the new cycle commit and its guard write has not
		// exposed either Source under the new deadline.
		bound = time.Unix(1, 0)
	}
	for _, decision := range []*epoch.Decision{s.current, s.pendingDecision} {
		if decision != nil && decision.Header.ValidUntil.After(bound) {
			bound = decision.Header.ValidUntil
		}
	}
	return bound
}

// A reopened root owns no old contacts. Only the durable exposure history can
// tie a previous wave to the configured Source pair; if it disagrees, keep the
// old producer guard intact until the operator restores that plan.
func (s *State) recoverSourceWaveGuard() error {
	if !s.distribution.CycleActive && len(s.distribution.History) == 0 {
		return nil
	}
	if !s.config.sourceInfo.Configured {
		if s.distribution.CycleActive {
			return &RecoveryRequiredError{Reason: "active Source journal has no configured Source plan"}
		}
		// A terminal journal has no contact to resume. Offline readers leave
		// its previously committed Duty producer intact without reclaiming it.
		return nil
	}
	for _, exposure := range s.distribution.History {
		if exposure != s.config.sourceInfo.Exposures[0] && exposure != s.config.sourceInfo.Exposures[1] {
			return &RecoveryRequiredError{Reason: "Source exposure history does not match the configured Source plan"}
		}
	}
	now, err := trustedNow(s.config, s.distribution)
	if err != nil {
		if len(s.distribution.History) == 0 && !s.config.retainedHistory {
			// No contact has been recorded; an optional pre-contact live guard
			// stays untouched until ordinary recovery can observe time.
			return nil
		}
		// Verify the original retained producer without expiring, replacing or
		// creating any Duty while time is uncertain.
		clock := func() time.Time { return time.Unix(max(1, s.distribution.TrustedTimeFloor), 0) }
		roles, openErr := duty.OpenRetainedOperation(context.Background(), duty.Config{Root: s.config.localRoles, Clock: clock})
		if openErr != nil {
			return errors.Join(&RecoveryRequiredError{Reason: "retained Source guard is unavailable"}, err, openErr)
		}
		if len(s.distribution.History) == 0 {
			return roles.Close()
		}
		var expected [2]duty.Duty
		for index, identity := range s.config.sourceInfo.Identities {
			expected[index] = duty.Duty{Identity: identity, Family: sha256.Sum256([]byte(s.config.sourceInfo.Families[index]))}
		}
		checkErr := roles.CheckSourceExposures(sourceProducer("exposure", s.config.root), expected, s.sourceExposureBound())
		if checkErr != nil {
			checkErr = errors.Join(&RecoveryRequiredError{Reason: "retained Source guard is invalid"}, err, checkErr)
		}
		return errors.Join(checkErr, roles.Close())
	}
	return s.releaseJoinedSourceWaveAt(now)
}

func (s *State) retainSourceServer() error {
	if s.current == nil {
		return errors.New("direct Source server has no current identity")
	}
	roles, err := duty.OpenOperation(context.Background(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock, Create: !s.config.retainedHistory})
	if err != nil {
		return err
	}
	err = roles.Claim(sourceProducer("server", s.config.root), []duty.Duty{sourceServerDuty(s.current)})
	if errors.Is(err, duty.ErrLocalRoleProducerRetained) {
		err = errors.Join(&RecoveryRequiredError{Reason: "serving Source producer has no joined removal"}, err)
	}
	return errors.Join(err, roles.Close())
}

// sourceServerDuty projects one verified decision without copying it. A nil
// decision keeps the zero-value projection: no identity, the empty family hash
// and a zero bound.
func sourceServerDuty(decision *epoch.Decision) duty.Duty {
	if decision == nil {
		return duty.Duty{Family: sha256.Sum256(nil), Class: "direct-source", State: "live"}
	}
	return duty.Duty{Identity: decision.Snapshot.NodeID, Family: sha256.Sum256([]byte(decision.Snapshot.DeclaredFamily)),
		Class: "direct-source", State: "live", NotAfter: decision.Snapshot.ValidUntil}
}

// The original State calls this only after its last accepted handler joins.
// This updates its already claimed producer; a new State must still use Claim.
// Retained opening refuses lost history instead of creating a fresh journal.
func (s *State) releaseSourcePredecessors() error {
	if s.current == nil {
		return errors.New("direct Source server has no current identity")
	}
	roles, err := duty.OpenOperation(context.Background(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock})
	if err != nil {
		return err
	}
	return errors.Join(roles.Replace(sourceProducer("server", s.config.root), []duty.Duty{sourceServerDuty(s.current)}), roles.Close())
}

// servingDutySet keeps distinct still-servable identity/family pairs. When a
// successor reuses both, its authenticated bound replaces the old record.
func servingDutySet(decision *epoch.Decision, predecessors []duty.Duty) []duty.Duty {
	duties := append([]duty.Duty(nil), predecessors...)
	current := sourceServerDuty(decision)
	for index := range duties {
		if duties[index].Identity == current.Identity && duties[index].Family == current.Family {
			duties[index] = current
			return duties
		}
	}
	return append(duties, current)
}

func (s *State) releaseSourceServer() error {
	if !s.config.sourceInfo.Serving {
		return nil
	}
	roles, err := duty.OpenOperation(context.Background(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock})
	if err != nil {
		return err
	}
	return errors.Join(roles.Remove(sourceProducer("server", s.config.root)), roles.Close())
}

func sourceProducer(kind, root string) [32]byte {
	return sha256.Sum256([]byte("ardents-h3-local-source-" + kind + "-v1\x00" + root))
}
