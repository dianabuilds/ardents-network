//go:build connection_limits

package connection

import (
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func (s *limitedState) detach() {
	if !s.detached {
		s.detached = true
		if s.episode.Start(s.flow.Generation(), time.Now()) != nil {
			s.stopped = true
		}
		s.signal()
	}
}

func (s *limitedState) Detach(generation uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.live(generation) {
		return transfer.ErrIntegrity
	}
	s.detach()
	return nil
}

func (s *limitedState) joined() bool {
	return s.reader == nil && s.writer == nil && !s.reading && !s.writing && !s.selecting
}

// Reader chooses the next proposal (offered == 0). Publisher retains
// the exact offered number. The existing episode owns time and retries.
func (s *limitedState) BeginReplacement(offered uint64) (*transfer.RecoveryTicket, transfer.ReplayOffsets, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var empty transfer.ReplayOffsets
	if s.stopped || !s.detached || !s.joined() || s.proposal != nil {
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
	return s.episode.Reject(t, cause)
}

// The Attachment authenticates the peer and rechecks original authority
// outside this component. Check both ranges before responding and again
// at installation. Retain failed proposals through joined rejection.
func (s *limitedState) check(t *transfer.RecoveryTicket, p wire.Continuity) error {
	if s.stopped || !s.detached || t == nil || s.proposal != t || p.Role == s.role ||
		p.Role != wire.RoleInitiator && p.Role != wire.RolePublisher || p.AttachmentGeneration != t.Generation() || !time.Now().Before(t.Deadline()) {
		return transfer.ErrIntegrity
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
	if err := s.check(t, p); err != nil {
		return err
	}
	if err := s.flow.Install(s.episode, t, p, reader); err != nil {
		return err
	}
	s.detached = false
	s.proposal = nil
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
	s.stopped = true
	s.episode.Stop()
	s.signal()
	if !s.joined() || s.proposal != nil {
		return false
	}
	s.flow.Retire()
	s.flow = nil
	s.receive.release()
	s.send.release()
	releaseLimitedBase()
	return true
}
