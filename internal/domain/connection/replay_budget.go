package connection

import (
	"slices"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
)

const replayWindowsPerOwner = 4

// ReplayBudget is the send expansion sublimit of a Reader or Publication.
// Its zero value is ready. The shared Endpoint lock protects both queues.
type ReplayBudget struct {
	windows int
	waiting []*replayRequest
}

// One serialized Application write may wait per Stream. A grant holds a
// specific window through the final authority check, without allocating it.
type replayRequest struct {
	size    uint64 // Replay space needed for this write, immutable after registration.
	ready   chan struct{}
	granted bool
}

func (m *endpointMemory) available(b *ReplayBudget) bool {
	return b.windows < replayWindowsPerOwner && m.expanded <= expansionLimit-transfer.ReplayExpansion
}

func (m *endpointMemory) take(b *ReplayBudget) {
	b.windows++
	m.expanded += transfer.ReplayExpansion
}

// Assign the returned capacity to the oldest writer of the next eligible
// owner. Move that owner to the back if it has more outstanding work.
func (m *endpointMemory) giveBack(b *ReplayBudget) {
	b.windows--
	m.expanded -= transfer.ReplayExpansion
	for i, next := range m.owners {
		if !m.available(next) {
			continue
		}
		m.owners = slices.Delete(m.owners, i, i+1)
		req := next.waiting[0]
		next.waiting = slices.Delete(next.waiting, 0, 1)
		if len(next.waiting) > 0 {
			m.owners = append(m.owners, next)
		}
		m.take(next)
		req.granted = true
		close(req.ready)
		return
	}
}

// Claim a free window or join the queue under the same return lock.
// Both grants survive the authority check without holding the budget lock.
func (s *Stream) replayWaitLocked(size int) <-chan struct{} {
	m, b := s.memory, s.replayBudget
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := s.request; r != nil {
		if r.granted {
			return nil
		}
		return r.ready
	}
	r := &replayRequest{size: uint64(size)}
	s.request = r
	if m.available(b) {
		m.take(b)
		r.granted = true
		return nil
	}
	r.ready = make(chan struct{})
	if len(b.waiting) == 0 {
		m.owners = append(m.owners, b)
	}
	b.waiting = append(b.waiting, r)
	return r.ready
}

// An ACK, canceled operation or failed fence can make a pending request
// obsolete, even after the allocator assigned the window.
func (s *Stream) withdrawReplayLocked() {
	r := s.request
	if r == nil {
		return
	}
	s.request = nil
	m, b := s.memory, s.replayBudget
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.granted {
		m.giveBack(b)
		return
	}
	i := slices.Index(b.waiting, r)
	b.waiting = slices.Delete(b.waiting, i, i+1)
	if len(b.waiting) == 0 {
		i = slices.Index(m.owners, b)
		m.owners = slices.Delete(m.owners, i, i+1)
	}
}

func (s *Stream) expandReplayLocked(size int) bool {
	if s.replayBudget == nil || s.replayReserved || !s.transfer.CanExpandSendReplay(size) {
		return false
	}
	m, b := s.memory, s.replayBudget
	m.mu.Lock()
	if s.request != nil && s.request.granted {
		s.request = nil
	} else if s.request == nil && m.available(b) {
		m.take(b)
	} else {
		m.mu.Unlock()
		return false
	}
	m.mu.Unlock()
	if !s.transfer.ExpandSendReplay(size) {
		m.mu.Lock()
		m.giveBack(b)
		m.mu.Unlock()
		return false
	}
	s.replayReserved = true
	return true
}
