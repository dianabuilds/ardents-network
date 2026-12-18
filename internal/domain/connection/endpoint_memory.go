package connection

import (
	"sync"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
)

// One installed Endpoint per process. Starting another Reader, Publication
// or generation cannot mint another allowance. No owner, identity or data
// is retained here after its last waiting write leaves the queue.
var processMemory endpointMemory

const (
	// Snapshot, envelope, old and new decoder scratch, TLS plaintext
	// staging and headroom for control and replacement records.
	recordReserve  = 256 << 10
	initialReserve = transfer.ContinuousStorage + recordReserve
	baseLimit      = 320 * initialReserve
	expansionLimit = 16 << 20
)

// Stream.mu may enter this lock. The allocator never enters a Stream or
// performs I/O. Base and expansion are non-borrowing parts of one ceiling.
type endpointMemory struct {
	mu       sync.Mutex
	base     int64
	expanded int
	owners   []*ReplayBudget
}

// Initial Continuity can enable the peer to send before local Application
// handoff. Cover the larger profile before either authentication flight.
// Only the original Attachment owns this claim until it transfers it.
func (m *endpointMemory) reserveInitial(owner *AuthenticatedAttachment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if initialReserve > baseLimit-m.base {
		return endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable})
	}
	m.base += initialReserve
	owner.memory = m
	return nil
}

// Both transitions run under the initial owner's lock. A setup failure
// returns the claim after physical close. A successful handoff narrows it
// only once the immutable workload is known.
func (owner *AuthenticatedAttachment) releaseInitialLocked() {
	if m := owner.memory; m != nil {
		owner.memory = nil
		m.mu.Lock()
		m.base -= initialReserve
		m.mu.Unlock()
	}
}

func (owner *AuthenticatedAttachment) transferMemoryLocked(s *Stream) {
	m := owner.memory
	owner.memory = nil
	s.memory = m
	s.charge = initialReserve
	if !s.continuous {
		s.charge = transfer.PlainStorage + recordReserve
		m.mu.Lock()
		m.base -= initialReserve - s.charge
		m.mu.Unlock()
	}
}

// Final retirement follows the join of both actors and replacement users.
func (s *Stream) releaseMemoryLocked() {
	m := s.memory
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.base -= s.charge
	s.charge = 0
	if s.replayReserved {
		s.replayReserved = false
		m.giveBack(s.replayBudget)
	}
	s.memory = nil
}
