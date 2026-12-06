package channel

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// JoinReceiveReservation holds the offered receive capacity on the original
// framing budget before the JOIN request advertises it.
type JoinReceiveReservation struct {
	self   *JoinReceiveReservation
	owner  *Session
	credit uint32
	taken  atomic.Bool
}

// One bounded incoming frame and one outgoing Service TLS batch may coexist
// with the advertised receive storage. Outbound ARDP encoding has its own
// writer-turn charge.
const joinBatchMemory = 2 * ardp.MaximumJoinBytes

// A selected JOIN frame holds its queue charge while one frame at each
// Forwarding level enters the same principal's writer. Leave enough space
// for that simultaneous output when choosing the long-lived receive offer.
const joinOutputHeadroom = ardp.MaximumJoinBytes + ardp.HeaderSize + 2*(ardp.MaximumBodySize+ardp.HeaderSize)

// RetainJoinBatch lends the original JOIN's outgoing buffer through one outer
// TLS write. The writer clears its used bytes and relinquishes the buffer
// before releasing the borrow.
func (l *Lane) RetainJoinBatch() ([]byte, func(), error) {
	if l == nil || l.s == nil {
		return nil, nil, net.ErrClosed
	}
	s := l.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.joinReceiveLane != l || l.closed || l.outputEOF || s.stopped || s.finishingRole || s.ctx.Err() != nil {
		return nil, nil, net.ErrClosed
	}
	if s.joinBatchActive {
		return nil, nil, errors.New("route JOIN batch is already retained")
	}
	if s.joinBatchBuffer == nil {
		s.joinBatchBuffer = make([]byte, ardp.MaximumJoinBytes)
	}
	s.joinBatchActive = true
	s.writes.Add(1)
	return s.joinBatchBuffer, sync.OnceFunc(func() {
		s.mu.Lock()
		s.joinBatchActive = false
		s.mu.Unlock()
		s.writes.Done()
	}), nil
}

// ReserveJoinReceive prefers the largest supported window the original
// principal can fund without expanding its aggregate memory bound.
func (s *Session) ReserveJoinReceive() (*JoinReceiveReservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.finishingRole || s.ctx.Err() != nil {
		return nil, net.ErrClosed
	}
	for _, credit := range ardp.JoinReceiveOffers() {
		if s.queues.reserveLeaving(uint64(credit)+joinBatchMemory, joinOutputHeadroom) {
			reservation := &JoinReceiveReservation{owner: s, credit: credit}
			reservation.self = reservation
			return reservation, nil
		}
	}
	return nil, errors.New("route JOIN receive capacity unavailable")
}

// Credit is the offer for the local receiving direction.
func (r *JoinReceiveReservation) Credit() uint32 { return r.credit }

// Release returns an untransferred offer after setup refuses or ends.
func (r *JoinReceiveReservation) Release() {
	if r != nil && r.self == r && r.taken.CompareAndSwap(false, true) {
		r.owner.queues.release(uint64(r.credit) + joinBatchMemory)
	}
}

// PrepareNegotiatedJoined consumes the original receive reservation once.
// Its caller validates the peer grant and the local offer in the paired RESULT
// before starting this session. A received byte uses already reserved memory.
func (s *Session) PrepareNegotiatedJoined(ctx context.Context, conn net.Conn, end time.Time, remaining uint64, check func() error, receive *JoinReceiveReservation, sendCredit uint32) (*Session, *Lane, error) {
	if receive == nil || receive.self != receive || receive.owner != s ||
		!ardp.ValidJoinReceiveCredit(sendCredit) || !receive.taken.CompareAndSwap(false, true) {
		return nil, nil, errors.New("route JOIN credit reservation invalid")
	}
	joined, lane, err := s.PrepareJoined(ctx, conn, end, remaining, check)
	if err != nil {
		s.queues.release(uint64(receive.credit) + joinBatchMemory)
		return nil, nil, err
	}
	lane.sendWindow, lane.credit = sendCredit, sendCredit
	lane.sendCreditMetric.Increase(uint64(sendCredit - Window))
	lane.receiveWindow, lane.receive = receive.credit, receive.credit
	lane.receiveCreditMetric.Increase(uint64(receive.credit - Window))
	lane.input.reserve(make([]byte, receive.credit))
	joined.joinReceiveLane = lane
	return joined, lane, nil
}
