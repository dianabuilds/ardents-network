//go:build join_limits

package channel

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type nestedStream struct {
	stopHolder                    context.CancelCauseFunc
	holder                        bool
	accounts                      [2]*nestedAccount
	conn                          net.Conn
	lane                          *Lane
	input, output                 []byte
	creditEnd                     time.Time
	interruptDone, awaitingCredit bool
}

// BindNested takes exclusive use of an established data TLS stream for
// one initial flight. No OPEN, presentation, RESULT or edition selection.
// For two active children use BindNestedSiblings before either sends.
func (r *JoinReservation) BindNested(secured *tls.Conn) error {
	if r == nil || r.self != r || !r.side || secured == nil {
		return ErrJoinCapacity
	}
	l := lowerFramingLane(secured)
	if l == nil || l.s != r.interior || lowerFramingLane(l.s.conn) != r.child ||
		!transport.RetainedTLSReady(l.s.conn, joinPiece+joinOverhead) {
		return ErrJoinCapacity
	}
	conn, err := transport.RetainBoundedTLS(secured, joinPiece)
	if err != nil {
		return err
	}
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return err
	}
	if !r.freshNested() || l.s.lanes[l.id] != l || l.s.live != 1 || l.handshake || !l.openEmitted || l.s.forwardingLane != l ||
		!l.nestedIdle() || !r.child.nestedIdle() || l.s.joins.nested != nil || r.entry.joins.nested != nil {
		return ErrJoinCapacity
	}
	// The issuing Source reserves one protected Stock terminal sibling on
	// these parents. Its enclosing Entry records are dispatched at the sole
	// Interior reader instead of being counted against the JOIN accounts.
	shared := r.stock && r.opening != nil
	if shared && (r.opening.group == nil || r.opening.group.paired || r.opening.group.outer.buf == nil) {
		return ErrJoinCapacity
	}
	// The body buffers are in joinQueues. Count the length witnesses
	// independently against the original aggregate queue before use.
	if !r.bindingMatches(l, false) || r.opening != nil && !r.opening.peerWindow || r.opening == nil && !l.s.queues.reserve(nestedReceipts) {
		return ErrJoinCapacity
	}
	r.bindStream(l, conn, shared)
	if shared {
		g := r.opening.group
		m := &nestedDispatch{lengths: nestedLengths{buf: g.outer.buf}, single: true}
		m.credits[0].floor = uint64(r.child.grantedInputLocked())
		m.credits[1].floor = uint64(r.child.credit)
		r.entry.joins.dispatch = m
	}
	return nil
}

func (r *JoinReservation) freshNested() bool {
	return r.nested == nil && r.flow[0].active == nil && r.flow[1].active == nil && r.held[0] == joinMaximum()[0]+paidControlReserve && r.fits(0)
}

func (l *Lane) nestedIdle() bool {
	return !l.closed && !l.finished && !l.eof && !l.outputEOF && l.input.size() == 0 && !l.input.reading && l.paidOutput == nil && !l.s.writing && l.creditDone == nil && l.s.chargeOutput == nil && l.chargeOutput == nil && l.trafficLimit == 0
}

func (r *JoinReservation) bindStream(l *Lane, conn net.Conn, shared bool) {
	r.nested = &nestedStream{conn: conn, lane: l, input: make([]byte, ardp.HeaderSize+ardp.MaximumJoinBytes), output: make([]byte, ardp.HeaderSize+ardp.MaximumJoinBytes)}
	for i, leg := range []*Lane{l, r.child} {
		a := &nestedAccount{lane: leg, owner: r, level: i + 1, shared: shared, incoming: joinPromise(joinWindow)[i+1]}
		a.credits[0].floor = uint64(leg.grantedInputLocked())
		a.credits[1].floor = uint64(leg.credit)
		if r.opening != nil {
			o := r.opening
			if i == 0 {
				a.lengths.buf = o.group.private[o.index]
				if shared {
					a.lengths.minimum = joinMinimum + joinOverhead
				}
			} else if !shared {
				a.lengths.buf = o.group.outer.buf
			}
		} else if !shared {
			a.lengths.buf = make([]byte, 2*nestedPieces)
		} else if i == 0 {
			a.lengths.buf = make([]byte, nestedPieces)
		}
		r.nested.accounts[i] = a
		c := &leg.s.joins
		if c.nested == nil {
			c.nested = a
		} else {
			c.second = a
		}
	}
	go r.watchNested(r.nested)
}

func (r *JoinReservation) readyNested(input bool) error {
	if err := r.current(); err != nil {
		return err
	}
	if r.nested == nil || r.nested.holder || r.direction(input).active != nil {
		return errJoinFrame
	}
	l := r.nested.lane
	if l.closed || l.finished || l.eof || l.outputEOF || !time.Now().Before(l.end) {
		return net.ErrClosed
	}
	if r.gross < r.held[0] || !r.interior.solventNested() || !r.entry.solventNested() {
		return ErrJoinCapacity
	}
	return nil
}

// One watcher lives for the binding, including the interval after the
// payload tickets return when a CREDIT can still own a physical writer.
func (r *JoinReservation) watchNested(n *nestedStream) {
	var cause error
	select {
	case <-r.ctx.Done():
		cause = context.Cause(r.ctx)
	case <-r.caller.Done():
		cause = context.Cause(r.caller)
	case <-n.lane.ctx.Done():
		cause = context.Cause(n.lane.ctx)
	}

	r.lock()
	var stop context.CancelCauseFunc
	if n.stopHolder != nil && (r.ctx.Err() != nil || r.caller.Err() != nil) {
		stop = n.stopHolder
	}
	r.unlock()
	if stop != nil {
		stop(cause)
	}
	r.lock()
	r.stopNestedLocked(cause)
	// Interior propagates its own active DATA or enclosed CREDIT down
	// the original TLS stack. Entry can also own an independent CREDIT.
	inner := n.lane.interruptOutputLocked()
	var outer *outputDeadline
	if r.entry.active == r.child && r.entry.activeKind == ardp.KindCredit && !r.entry.joins.controlEnd(r.child).IsZero() {
		outer = r.child.boundSelectedOutputLocked(r.entry.joins.controlEnd(r.child))
	}
	r.unlock()

	// Deadline effects may block or re-enter the lower Session. A
	// failed interruption must retire the original physical owner.
	for _, d := range []*outputDeadline{outer, inner} {
		if d != nil {
			s := d.lane.s
			if _, err := s.applyOutputDeadline(d); err != nil {
				s.Retire(err)
			}
		}
	}
	r.lock()
	defer r.unlock()
	n.interruptDone = true
	r.releaseJoined()
}

// The first stop fixes the cleanup horizon. Do not change the shared
// child's read deadline, write horizon or future cleanup allowance.
func (r *JoinReservation) stopNestedLocked(cause error) {
	n := r.nested
	if !n.creditEnd.IsZero() {
		return
	}
	n.creditEnd = MinDeadline(n.lane.end, time.Now().Add(time.Second))
	if n.lane.cleanupEnd.IsZero() {
		n.lane.cleanupEnd = n.creditEnd
	}
	n.lane.stopLocked(cause)
	r.child.signalLocked()
}

// An earned CREDIT may be waiting for a turn at the first stop. It must
// keep the same bound when it becomes active. Called under Session.mu.
func (c *joinCapacity) creditDeadline(l *Lane) time.Time {
	if end := c.controlEnd(l); !end.IsZero() {
		return MinDeadline(l.end, end)
	}
	return l.end
}

// A shared Entry CREDIT remains a parent obligation while the other
// stream is live. Bound it on the last stop, not a sibling's local seal.
func (c *joinCapacity) controlEnd(l *Lane) time.Time {
	a := c.account(l)
	if a == nil {
		return time.Time{}
	}
	end := a.owner.nested.creditEnd
	if c.dispatch != nil && c.second != nil {
		other := c.second.owner.nested.creditEnd
		if end.IsZero() || other.IsZero() {
			return time.Time{}
		}
		if other.After(end) {
			end = other
		}
	}
	return end
}

// joiningCredit runs after the last data ticket. CREDIT can still be
// using the original enclosing writer. Recheck both owners on return.
func (r *JoinReservation) joiningCredit() bool {
	if r.nested.awaitingCredit {
		return true
	}
	for _, l := range []*Lane{r.nested.lane, r.child} {
		if l == r.child && r.entry.joins.second != nil {
			continue
		}
		if done := l.creditDone; done != nil {
			r.nested.awaitingCredit = true
			go func() {
				<-done
				r.lock()
				defer r.unlock()
				r.nested.awaitingCredit = false
				r.releaseJoined()
			}()
			return true
		}
	}
	return r.waitUnclassified()
}

// Check Entry again before asking Interior for a turn on every record.
func (l *Lane) waitEnclosingCredit(width int) error {
	l.s.mu.Lock()
	a := l.s.joins.account(l)
	l.s.mu.Unlock()
	if a == nil || a.lane != l || a.level != 1 || width <= transport.TLS13RecordOverhead {
		return errJoinFrame
	}
	return a.owner.waitNestedCredit(l, uint64(width-transport.TLS13RecordOverhead))
}

// Under both parent locks. On a shared lane writeEnd belongs to the
// current or previous Interior turn, possibly a retiring sibling's
// CREDIT. Each new turn installs its own deadline before physical I/O.
func (r *JoinReservation) nestedWriteEnd(l *Lane) time.Time {
	if r.entry.joins.dispatch != nil {
		return MinDeadline(l.writeEnd, r.child.end)
	}
	return MinDeadline(l.writeEnd, r.child.writeEnd)
}

// Wait outside the writer for the first complete piece at both levels.
// Lane.writePayload rechecks each actual record, including later pieces.
func (r *JoinReservation) waitNestedCredit(l *Lane, size uint64) error {
	var timer laneTimer
	defer timer.stop()
	n := min(size, joinPiece)
	var waiter *laneWaiter
	for {
		r.lock()
		if err := r.current(); err != nil {
			r.unlock()
			return err
		}
		if l.closed || l.outputEOF {
			r.unlock()
			return net.ErrClosed
		}
		if uint64(l.credit) >= n+transport.TLS13RecordOverhead &&
			uint64(r.child.credit) >= n+joinOverhead+transport.TLS13RecordOverhead {
			r.unlock()
			for _, p := range r.parents() {
				if p.check != nil {
					if err := p.observeOutput(); err != nil {
						return err
					}
				}
			}
			return nil
		}
		end := r.nestedWriteEnd(l)
		if waiter == nil {
			// Both lanes bound the same wait. Even the lane with enough
			// CREDIT can shorten the deadline while the other is blocked.
			waiter = l.notifyLocked()
			r.child.waiters = append(r.child.waiters, waiter)
			defer func() {
				r.lock()
				l.forgetLocked(waiter)
				r.child.forgetLocked(waiter)
				r.unlock()
			}()
		}
		r.unlock()
		if err := waitLaneOrFunding(waiter.ch, l.ctx.Done(), end, &timer); err != nil {
			return err
		}
	}
}

// WriteNested sends one complete lane-1 BYTES in one retained TLS call.
// Transfer the existing promise into the ordinary lower writer's holds.
// Each selected record moves to selectedOutputCharge then to Session.used.
func (r *JoinReservation) WriteNested(body []byte) error {
	if r == nil || r.self != r || len(body) < 1 || len(body) > ardp.MaximumJoinBytes {
		return errJoinFrame
	}
	r.lock()
	if err := r.readyNested(false); err != nil {
		r.unlock()
		return err
	}
	stream := r.nested
	size := uint64(ardp.HeaderSize + len(body))
	d := r.direction(false)
	if size > d.allowed-d.position || stream.lane.paidOutput != nil {
		r.unlock()
		return errJoinFrame
	}
	f := &JoinFrame{owner: r, size: size, left: joinWire(size)}
	d.active = f
	for i, p := range r.parents() {
		p.joins.selected += f.left[i+1]
	}
	r.unlock()

	raw := stream.output[:size]
	err := ardp.EncodeBytesInPlace(raw, 1, true)
	copy(raw[ardp.HeaderSize:], body)
	if err == nil {
		err = r.waitNestedCredit(stream.lane, size)
	}
	r.lock()
	for i, p := range r.parents() {
		p.joins.selected -= f.left[i+1]
	}
	if err = errors.Join(err, r.current()); err != nil || !time.Now().Before(r.nestedWriteEnd(stream.lane)) ||
		stream.lane.closed || !r.interior.solventNested() || !r.entry.solventNested() {
		if err == nil {
			err = ErrJoinCapacity
		}
		r.unlock()
		clear(raw)
		return errors.Join(err, r.ctx.Err(), r.caller.Err(), f.Cancel())
	}
	inner := r.takeNestedBudget(f.left)
	r.debit(0, size)
	f.left[0] = 0
	r.unlock()

	n, err := stream.conn.Write(raw)
	clear(raw)
	if n != len(raw) && err == nil {
		err = io.ErrShortWrite
	}

	r.lock()
	defer r.unlock()
	if err == nil && n == len(raw) {
		r.observeNestedOutput(joinWire(size), size)
	}
	r.returnNestedBudget(inner, &f.left, false)
	return f.finishLocked(false, errors.Join(err, r.ctx.Err(), r.caller.Err()))
}

// Transfer exact physical output to the existing writers while both parents
// are locked. A return restores only the pieces those writers did not debit.
func (r *JoinReservation) takeNestedBudget(cost joinAmounts) *paidFrameBudget {
	outer := &paidFrameBudget{lane: r.child, left: cost[2]}
	inner := &paidFrameBudget{lane: r.nested.lane, next: outer, left: cost[1]}
	r.nested.lane.paidOutput = inner
	r.nested.accounts[0].output, r.nested.accounts[1].output = inner, outer
	for i, p := range r.parents() {
		n := cost[i+1]
		r.held[i+1] -= n
		p.joins.live -= n
		p.paidOutputHeld += n
	}
	return inner
}

func (r *JoinReservation) returnNestedBudget(inner *paidFrameBudget, left *joinAmounts, control bool) {
	r.nested.lane.paidOutput = nil
	for i, b := range []*paidFrameBudget{inner, inner.next} {
		p := b.lane.s
		r.nested.accounts[i].output = nil
		if control {
			r.nested.accounts[i].roleControl[0] += left[i+1] - b.left
		} else {
			r.nested.accounts[i].data[0] += left[i+1] - b.left
		}
		left[i+1] = b.left
		p.paidOutputHeld -= b.left
		p.joins.live += b.left
		r.held[i+1] += b.left
	}
}

// ReadNested verifies one dedicated header before body consumption.
// Parent readers charge enclosing records independently as they arrive.
// No plaintext is handed out on partial input or an unmatched receipt.
func (r *JoinReservation) ReadNested(dst []byte) (int, error) {
	if r == nil || r.self != r || len(dst) < ardp.MaximumJoinBytes {
		return 0, errJoinFrame
	}
	r.lock()
	if err := r.readyNested(true); err != nil {
		r.unlock()
		return 0, err
	}
	stream := r.nested
	d := r.direction(true)
	f := &JoinFrame{owner: r, input: true}
	d.active = f
	remaining := d.allowed - d.position
	r.unlock()

	header := stream.input[:ardp.HeaderSize]
	_, err := io.ReadFull(stream.conn, header)
	size := uint64(binary.BigEndian.Uint32(header[12:])) + ardp.HeaderSize
	if err == nil && (!ardp.ValidJoinHeader(header) || header[6] != ardp.KindBytes || binary.BigEndian.Uint32(header[8:]) != 1 || size > remaining) {
		err = errJoinFrame
	}
	if err == nil {
		_, err = io.ReadFull(stream.conn, stream.input[ardp.HeaderSize:size])
	}
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	r.lock()
	defer r.unlock()
	defer clear(stream.input)
	if err == nil {
		f.size = size
		r.debit(0, size)
		before, after := joinPromise(remaining), joinPromise(remaining-size)
		for i, a := range stream.accounts {
			slack := before[i+1] - after[i+1] - joinWire(size)[i+1]
			if a.match(size) != nil || slack > a.incoming || !a.coversPending(slack) {
				err = errJoinFrame
				break
			}
			a.incoming -= slack
		}
	}
	if err = f.finishLocked(false, errors.Join(err, r.ctx.Err(), r.caller.Err())); err != nil {
		return 0, err
	}
	return copy(dst, stream.input[ardp.HeaderSize:size]), nil
}
