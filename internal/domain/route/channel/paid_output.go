package channel

import (
	"errors"
	"net"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Leave room in each paid account for refill, CREDIT and termination. The
// held bytes remain part of the original allowance. Control still pays its
// normal wire charges and uses its existing independent queue reservation.
const paidControlReserve = 16 << 10

var errFundingChanged = errors.New("route JOIN funding changed before payload selection")

// SetJoinFunding publishes the original acquisition's attempt at the same
// lock as payload selection. A failed attempt remains current for the next
// operation. Only the acquisition starts attempts and clears successful ones.
func (l *Lane) SetJoinFunding(done <-chan struct{}) {
	l.s.mu.Lock()
	l.joinFunding = done
	l.s.mu.Unlock()
}

type paidFrameBlocked struct {
	changed <-chan struct{}
	held    bool
	grant   uint32 // Nonzero only when outstanding JOIN input blocked an otherwise paid frame.
}

func (*paidFrameBlocked) Error() string { return "route paid frame awaiting allowance" }

// paidFrameBudget protects the exact lower wire charges for one selected
// JOIN frame until the original writer has finished with them. A lower
// writer converts held bytes to the normal debit as it selects each frame.
type paidFrameBudget struct {
	lane *Lane
	next *paidFrameBudget
	left uint64 // guarded by lane.s.mu once held
}

// TLS record bounds and the exact lower lanes are immutable after the JOIN
// handshake. Discover them once for the original writer's lifetime.
type paidOutputPath struct {
	once  sync.Once
	lanes []*Lane
	limit int
}

func (s *Session) outputHeldLocked() uint64 {
	return s.paidOutputHeld + s.selectedOutputCharge
}

func (s *Session) availableLocked() uint64 {
	return s.limit - s.used - s.outputHeldLocked() - s.joins.reserved()
}

func (s *Session) paidFrameBlockedLocked() *paidFrameBlocked {
	if s.paidOutputChanged == nil {
		s.paidOutputChanged = make(chan struct{})
	}
	return &paidFrameBlocked{changed: s.paidOutputChanged, held: s.outputHeldLocked() != 0}
}

func (s *Session) signalPaidOutputLocked() {
	if s.paidOutputChanged != nil {
		close(s.paidOutputChanged)
		s.paidOutputChanged = nil
	}
}

func (p *paidOutputPath) frame(conn net.Conn, size int) (*paidFrameBudget, error) {
	p.once.Do(func() {
		for lower := lowerFramingLane(conn); lower != nil; lower = lowerFramingLane(lower.s.conn) {
			p.lanes = append(p.lanes, lower)
		}
		if len(p.lanes) != 0 {
			p.limit = transport.TLSWriteLimit(conn)
		}
	})
	if len(p.lanes) == 0 {
		return nil, nil
	}
	if p.limit <= 0 {
		return nil, errors.New("nested lane record capacity unavailable")
	}
	records := (size + p.limit - 1) / p.limit
	budgets := make([]paidFrameBudget, len(p.lanes))
	for i, lane := range p.lanes {
		// The retained TLS writer splits at the enclosing lane's record
		// bound, so each of these records fits one frame at every depth.
		size += records * (transport.TLS13RecordOverhead + ardp.HeaderSize)
		budgets[i] = paidFrameBudget{lane: lane, left: uint64(size)}
		if i != 0 {
			budgets[i-1].next = &budgets[i]
		}
	}
	return &budgets[0], nil
}

// Lock only down the original wire path. No currentness observation or I/O
// takes place while these claims are made or returned.
func (p *paidFrameBudget) hold(reserve uint64) error {
	if p == nil {
		return nil
	}
	l := p.lane
	s := l.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.finishingRole || l.closed || l.outputEOF {
		return net.ErrClosed
	}
	if p.left+reserve > s.availableLocked() {
		return s.paidFrameBlockedLocked()
	}
	if err := p.next.hold(reserve); err != nil {
		return err
	}
	s.paidOutputHeld += p.left
	return nil
}

func (p *paidFrameBudget) release() {
	for ; p != nil; p = p.next {
		s := p.lane.s
		s.mu.Lock()
		s.paidOutputHeld -= p.left
		if p.left != 0 {
			s.signalPaidOutputLocked()
		}
		s.mu.Unlock()
	}
}

// RefillShortage records a local allocation refusal before presentation.
// It remains the result for the first frame that cannot be paid.
type RefillShortage struct{ Cause error }

func (e *RefillShortage) Error() string { return e.Cause.Error() }
func (e *RefillShortage) Unwrap() error { return e.Cause }

func fundingState(f ReadFunding, required bool) (<-chan struct{}, error) {
	if f == nil {
		return nil, nil
	}
	done := f.Done()
	select {
	case <-done:
		err := f.Err()
		if _, ok := err.(*RefillShortage); ok && !required {
			return nil, nil
		}
		return nil, err
	default:
		return done, nil
	}
}

// OnlyCancellation identifies the expected error from interrupting a refill.
// An independent failure in a joined result still belongs to the work owner.
func OnlyCancellation(err, cause error) bool {
	if cause == nil || err == nil {
		return false
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, child := range wrapped.Unwrap() {
			if !OnlyCancellation(child, cause) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return OnlyCancellation(wrapped.Unwrap(), cause)
	default:
		return errors.Is(err, cause)
	}
}
