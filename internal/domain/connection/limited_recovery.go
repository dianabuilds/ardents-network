package connection

import (
	"errors"
	"io"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// The first final cause survives cleanup and wakes both Application calls.
// Outstanding physical tickets still have to finish or be rejected.
func (s *limitedState) stop(cause error) error {
	if s.stopErr == nil {
		s.stopErr = cause
		s.dropUnusedLocked(false)
		if s.episode != nil {
			s.episode.Stop()
		}
		s.signal()
	}
	return s.stopErr
}

// The Reader still has a deadline after local installation until the
// Publisher confirms. Retirement preserves both the deadline and the
// first final cause, which can differ from the reason to refuse progress.
func (s *limitedState) recoveryExpired() bool {
	return s.episode.Expired(time.Now())
}

func (s *limitedState) recoveryError() error {
	if s.recoveryExpired() {
		return s.stop(transfer.ErrRecoveryExhausted)
	}
	return s.stopErr
}

// An installed ring can hold retained bytes. An unused expansion is
// revocable even after assignment. Drop it before waiting for physical I/O.
// The reader can remember demand, never queue priority, across an outage.
func (s *limitedState) dropUnusedLocked(resume bool) {
	if !s.send.used {
		s.send.release()
	}
	s.resumeReceive = resume && (s.resumeReceive || s.receive.request != nil && !s.receive.used)
	if !s.receive.used {
		s.receive.release()
	}
}

// Only peer confirmation ends an episode. A Reader awaiting its first report
// still needs the original failure if this replacement is lost as well.
func (s *limitedState) confirmedLocked() {
	s.loss = nil
	s.confirmation.notify()
	if s.resumeReceive {
		s.resumeReceive = false
		if s.flow.CanGrowReceive() {
			s.receive.wait()
		}
	}
}

func (s *limitedState) detach() error {
	if !s.detached && s.stopErr == nil {
		s.detached = true
		s.dropUnusedLocked(true)
		if err := s.episode.Start(s.flow.Generation(), time.Now()); err != nil {
			return s.stop(err)
		}
		if s.proposal == nil || !s.episode.Owns(s.proposal) {
			if !s.episode.CanRetry(time.Now()) {
				return s.stop(transfer.ErrRecoveryExhausted)
			}
		}
		s.signal()
	}
	// An earlier loss may have started the episode while the record
	// actors were still in I/O. Their return can be the first expiry check.
	return s.recoveryError()
}

func (s *limitedState) Detach(generation uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.recordError(generation); err != nil {
		return err
	}
	return s.detach()
}

// Only record actors cross the mutex with a loan from this Attachment.
// A parked Application call owns its caller's slice and no ring span.
func (s *limitedState) recordsJoined() bool {
	return s.reader == nil && s.writer == nil && !s.selecting
}

// Reader chooses the next proposal (offered == 0). Publisher retains
// the exact offered number. The existing episode owns time and retries.
func (s *limitedState) BeginReplacement(offered uint64) (*transfer.RecoveryTicket, transfer.ReplayOffsets, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var empty transfer.ReplayOffsets
	if err := s.recoveryError(); err != nil {
		return nil, empty, err
	}
	if !s.detached || !s.recordsJoined() || s.proposal != nil {
		return nil, empty, transfer.ErrIntegrity
	}
	var err error
	switch {
	case s.role == wire.RoleInitiator && offered == 0:
		s.proposal, err = s.episode.Begin(s.flow.Generation(), time.Now())
	case s.role == wire.RolePublisher && offered != 0:
		s.proposal, err = s.episode.BeginOffered(s.flow.Generation(), offered, time.Now())
	default:
		return nil, empty, transfer.ErrIntegrity
	}
	if err != nil {
		if errors.Is(err, transfer.ErrRecoveryExhausted) {
			s.stop(err)
		}
		return nil, empty, err
	}
	return s.proposal, s.flow.Offsets(), nil
}

func (s *limitedState) Reject(t *transfer.RecoveryTicket, cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t == nil || s.proposal != t || cause == nil {
		return transfer.ErrIntegrity
	}
	s.proposal = nil
	err := s.episode.Reject(t, cause)
	if !s.episode.CanRetry(time.Now()) {
		s.stop(transfer.ErrRecoveryExhausted)
	}
	return err
}

// The Attachment authenticates the peer and rechecks original authority
// outside this component. Check both ranges before responding and again
// at installation. Retain failed proposals through joined rejection.
func (s *limitedState) check(t *transfer.RecoveryTicket, p wire.Continuity) error {
	if !s.detached || t == nil || s.proposal != t || p.Role == s.role ||
		p.Role != wire.RoleInitiator && p.Role != wire.RolePublisher || p.AttachmentGeneration != t.Generation() {
		return transfer.ErrIntegrity
	}
	if err := s.recoveryError(); err != nil {
		return err
	}
	return s.flow.CheckReplacement(p)
}

func (s *limitedState) CheckReplacement(t *transfer.RecoveryTicket, p wire.Continuity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.check(t, p)
}

func (s *limitedState) InstallReplacement(t *transfer.RecoveryTicket, p wire.Continuity, reader *transfer.LimitReport) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.installLocked(t, p, reader)
}

func (s *limitedState) installLocked(t *transfer.RecoveryTicket, p wire.Continuity, reader *transfer.LimitReport) error {
	if err := s.check(t, p); err != nil {
		return err
	}
	if err := s.flow.Install(s.episode, t, p, reader); err != nil {
		if errors.Is(err, transfer.ErrRecoveryExhausted) {
			s.stop(err)
		}
		return err
	}
	s.detached = false
	s.proposal = nil
	if !s.flow.AwaitingConfirmation() {
		s.confirmedLocked()
	}
	s.signal()
	return nil
}

// Seal first. A false result leaves all buffer charges with their users.
// Retry after interruption and physical join. Repeated retirement is inert.
func (s *limitedState) Retire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil {
		return false
	}
	if s.recoveryError() == nil {
		s.stop(io.ErrClosedPipe)
	}
	if !s.recordsJoined() || s.reading || s.writing || s.proposal != nil {
		return false
	}
	s.flow.Retire()
	s.flow = nil
	s.receive.release()
	s.send.release()
	releaseLimitedBase()
	return true
}

func (s *limitedState) generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil {
		return 0
	}
	return s.flow.Generation()
}

func (s *limitedState) offsets() transfer.ReplayOffsets {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil {
		return transfer.ReplayOffsets{}
	}
	return s.flow.Offsets()
}

func (s *limitedState) sameGeneration() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow != nil && s.flow.SameGeneration()
}

func (s *limitedState) canReplace() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow != nil && s.writer == nil && !s.selecting && s.flow.CanReplace()
}

// ensureRecovery starts the original recovery episode before any old actor is
// joined. An already detached loss keeps its first episode and cause.
func (s *limitedState) ensureRecovery(generation uint64, cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil || s.flow.Generation() != generation {
		return transfer.ErrIntegrity
	}
	if s.stopErr != nil {
		return s.recoveryError()
	}
	if cause != nil && s.loss == nil {
		s.loss = cause
	}
	if !s.detached {
		if err := s.detach(); err != nil {
			return err
		}
	}
	// Stream.mu is held by the caller. Transfer the deadline to the
	// retirement watcher only after the new interruption has been accepted.
	if err := s.recoveryError(); err != nil {
		return err
	}
	s.confirmation.notify()
	return nil
}

func (s *limitedState) lostState() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil {
		return false, transfer.ErrIntegrity
	}
	return s.detached, s.stopErr
}

func (s *limitedState) lossCause() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loss
}

func (s *limitedState) canRetry(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.episode != nil && s.episode.CanRetry(now) && s.proposal == nil
}

func (s *limitedState) episodeDeadline() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.episode == nil {
		return time.Time{}
	}
	return s.episode.Deadline()
}

func (s *limitedState) proposalDeadline(t *transfer.RecoveryTicket, at time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.episode == nil || s.proposal != t || !s.episode.Owns(t) || s.stopErr != nil {
		return time.Time{}
	}
	end := s.episode.ObserveProposal(t, at)
	if end.IsZero() {
		s.stop(transfer.ErrRecoveryExhausted)
	}
	return end
}

// reservePublisherProposal reserves the offered generation before the new
// physical Attachment is acquired. The old Attachment remains usable until the
// authenticated proposal reaches installation and the original actors join.
func (s *limitedState) reservePublisherProposal(offered uint64, now time.Time) (*transfer.RecoveryTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil || s.role != wire.RolePublisher || s.proposal != nil || offered == 0 {
		return nil, transfer.ErrIntegrity
	}
	if err := s.recoveryError(); err != nil {
		return nil, err
	}
	ticket, err := s.episode.BeginOffered(s.flow.Generation(), offered, now)
	if err != nil {
		if errors.Is(err, transfer.ErrRecoveryExhausted) {
			s.stop(err)
		}
		return nil, err
	}
	s.proposal = ticket
	return ticket, nil
}

func (s *limitedState) installReplacementAck(ticket *transfer.RecoveryTicket, peer wire.Continuity, ack *wire.Acknowledgement) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var reader *transfer.LimitReport
	if ack != nil {
		if ack.Terminal || ack.TerminalConfirmation {
			return transfer.ErrIntegrity
		}
		reader = &transfer.LimitReport{Generation: ack.AttachmentGeneration, Retained: ack.Offset, Limit: ack.Limit}
	}
	return s.installLocked(ticket, peer, reader)
}
