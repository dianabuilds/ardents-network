package connection

import (
	"sync"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
)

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

// A failed setup returns its initial claim under the owner's lock.
func (owner *AuthenticatedAttachment) releaseInitialLocked() {
	if m := owner.memory; m != nil {
		owner.memory = nil
		m.mu.Lock()
		m.base -= initialReserve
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
