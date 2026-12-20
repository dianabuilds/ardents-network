package channel

import (
	"errors"
	"sync/atomic"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// ForwardingReceive owns a paid parent's reserved receive window. It is
// acquired before the window handshake and transferred once to framing.
type ForwardingReceive struct {
	self  *ForwardingReceive
	owner *Budget
	taken atomic.Bool
}

func (q *Budget) ReserveForwardingReceive() (*ForwardingReceive, error) {
	if q == nil || !q.reserve(uint64(ardp.ForwardingWindow)) {
		return nil, errors.New("route forwarding receive capacity unavailable")
	}
	r := &ForwardingReceive{owner: q}
	r.self = r
	return r, nil
}

// Available checks that the original reservation is still untransferred.
func (r *ForwardingReceive) Available() bool {
	return r != nil && r.self == r && !r.taken.Load()
}

// Release returns a reservation after refused setup has joined.
func (r *ForwardingReceive) Release() {
	if r != nil && r.self == r && r.taken.CompareAndSwap(false, true) {
		r.returnWindow()
	}
}

func (r *ForwardingReceive) returnWindow() {
	r.owner.release(uint64(ardp.ForwardingWindow))
}

// UseForwardingReceive transfers the pre-admission reservation to a prepared
// role session. The caller starts the reader only after this transfer.
func (s *Session) UseForwardingReceive(r *ForwardingReceive) error {
	if r == nil || r.self != r || r.owner != s.queues {
		return errors.New("route forwarding receive reservation differs")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.started || s.nodeCarrier || s.dedicated || s.forwardingReceive != nil ||
		len(s.lanes) != 0 || !r.taken.CompareAndSwap(false, true) {
		return errors.New("route forwarding receive reservation unavailable")
	}
	s.forwardingReceive = r
	return nil
}

func (s *Session) prepareForwardingChildLocked(l *Lane, body []byte) {
	if s.forwardingReceive == nil {
		return
	}
	recipient, err := ardp.DecodeOpen(body)
	if err != nil || recipient.Purpose != uint8(ardp.PurposeForwarding) && recipient.Purpose != uint8(ardp.PurposeDataJoin) {
		return
	}
	l.forwardingChild = true
	s.borrowForwardingWindowLocked(l)
}

// borrowForwardingWindowLocked lends the original reservation to one child.
// An already open child may have bytes charged individually to the queue.
func (s *Session) borrowForwardingWindowLocked(l *Lane) bool {
	if !l.forwardingChild || l.closed || l.eof || l.finished || l.receiveWindow != Window || (l.input.storage != nil && (s.joins.nestedLane(l) || s.joins.setupLane(l))) ||
		s.forwardingReceive == nil || s.forwardingLane != nil || s.stopped || s.finishingRole || s.ctx.Err() != nil {
		return false
	}
	if s.forwardingBuffer == nil {
		s.forwardingBuffer = make([]byte, ardp.ForwardingWindow)
	}
	s.forwardingLane = l
	buffered := l.input.size()
	l.input.reserve(s.forwardingBuffer)
	if buffered != 0 {
		s.queues.release(uint64(buffered))
	}
	l.receiveWindow = ardp.ForwardingWindow
	extra := ardp.ForwardingWindow - Window
	l.receive += extra
	l.queuedCredit += extra
	l.receiveCreditMetric.Increase(uint64(extra))
	return true
}

func (s *Session) announceForwardingCredit(l *Lane) error {
	s.mu.Lock()
	funded := s.forwardingLane == l
	s.mu.Unlock()
	if !funded {
		return nil
	}
	return s.write(l, ardp.ForwardingCredit(l.id), false)
}

// Readable bytes or a physical input in progress can keep a finished lane
// attached. Only the borrower of the funded window wakes eligible siblings.
func (s *Session) detachFinishedLaneLocked(l *Lane) {
	if !l.finished || l.input.size() != 0 || l.input.reading {
		return
	}
	l.relay.retire(s)
	delete(s.lanes, l.id)
	if s.forwardingLane != l {
		return
	}
	s.forwardingLane = nil
	l.input = laneInput{}
	for _, candidate := range s.lanes {
		if candidate.forwardingChild && !candidate.closed && !candidate.finished {
			candidate.signalLocked()
		}
	}
}
