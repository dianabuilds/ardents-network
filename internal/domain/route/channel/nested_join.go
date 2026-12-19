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
	conn          net.Conn
	lane          *Lane
	input, output []byte
	joining       bool
}

// BindNested takes exclusive use of an established data TLS stream for
// one initial flight. No OPEN, presentation, RESULT or edition selection.
// Only one physical stream may own the unclassified Entry input here.
// Independent sibling reservations remain on both accounts.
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
	if r.nested != nil || r.flow[0].active != nil || r.flow[1].active != nil ||
		r.held[0] != joinMaximum()[0]+paidControlReserve || l.s.lanes[l.id] != l || l.s.live != 1 ||
		l.closed || l.finished || l.eof || l.outputEOF || l.handshake || !l.openEmitted || l.s.forwardingLane != l ||
		l.s.joins.nested != nil || r.entry.joins.nested != nil || !r.fits(0) {
		return ErrJoinCapacity
	}
	for _, leg := range []*Lane{l, r.child} {
		if leg.input.size() != 0 || leg.paidOutput != nil || leg.s.writing || leg.creditDone != nil || leg.s.chargeOutput != nil || leg.chargeOutput != nil || leg.trafficLimit != 0 {
			return ErrJoinCapacity
		}
	}
	// The body buffers are in joinQueues. Count the length witnesses
	// independently against the original aggregate queue before use.
	if !l.s.queues.reserve(nestedReceipts) {
		return ErrJoinCapacity
	}
	r.nested = &nestedStream{conn: conn, lane: l, input: make([]byte, ardp.HeaderSize+ardp.MaximumJoinBytes), output: make([]byte, ardp.HeaderSize+ardp.MaximumJoinBytes)}
	for i, leg := range []*Lane{l, r.child} {
		leg.s.joins.nested = &nestedAccount{lane: leg, owner: r, level: i + 1, incoming: joinPromise(joinWindow)[i+1], receipts: make([]uint16, 0, nestedPieces)}
	}
	return nil
}

func (r *JoinReservation) readyNested(input bool) error {
	if err := r.current(); err != nil {
		return err
	}
	if r.nested == nil || r.direction(input).active != nil {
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

// A cancellation wakes a blocked lower read or credit wait on this
// original lane. Join the interruption before giving up the ticket.
func (r *JoinReservation) watchNested(l *Lane) func() {
	watch := func(ctx context.Context) func() {
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			defer close(done)
			l.s.mu.Lock()
			l.stopLocked(context.Cause(ctx))
			l.s.mu.Unlock()
		})
		return func() {
			if !stop() {
				<-done
			}
		}
	}
	a, b := watch(r.ctx), watch(r.caller)
	return func() { a(); b() }
}

// joiningCredit runs after the last data ticket. CREDIT can still be
// using the original enclosing writer. Recheck both owners on return.
func (r *JoinReservation) joiningCredit() bool {
	if r.nested.joining {
		return true
	}
	for _, l := range []*Lane{r.nested.lane, r.child} {
		if done := l.creditDone; done != nil {
			r.nested.joining = true
			go func() {
				<-done
				r.lock()
				defer r.unlock()
				r.nested.joining = false
				r.releaseJoined()
			}()
			return true
		}
	}
	return false
}

// Check Entry again before asking Interior for a turn on every record.
func (l *Lane) waitEnclosingCredit(width int) error {
	l.s.mu.Lock()
	a := l.s.joins.nested
	l.s.mu.Unlock()
	if a == nil || a.lane != l || a.level != 1 || width <= transport.TLS13RecordOverhead {
		return errJoinFrame
	}
	return a.owner.waitNestedCredit(l, uint64(width-transport.TLS13RecordOverhead))
}

// Wait outside the writer for the first complete piece at both levels.
// Lane.writePayload rechecks each actual record, including later pieces.
func (r *JoinReservation) waitNestedCredit(l *Lane, size uint64) error {
	var timer laneTimer
	defer timer.stop()
	n := min(size, joinPiece)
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
		var blocked *Lane
		if uint64(l.credit) < n+transport.TLS13RecordOverhead {
			blocked = l
		} else if uint64(r.child.credit) < n+joinOverhead+transport.TLS13RecordOverhead {
			blocked = r.child
		}
		if blocked == nil {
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
		end := MinDeadline(l.writeEnd, r.child.writeEnd)
		w := blocked.notifyLocked()
		r.unlock()
		err := waitLaneOrFunding(w.ch, l.ctx.Done(), end, &timer)
		blocked.s.mu.Lock()
		blocked.forgetLocked(w)
		blocked.s.mu.Unlock()
		if err != nil {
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
	join := r.watchNested(stream.lane)
	if err == nil {
		err = r.waitNestedCredit(stream.lane, size)
	}
	r.lock()
	for i, p := range r.parents() {
		p.joins.selected -= f.left[i+1]
	}
	if err = errors.Join(err, r.current()); err != nil || !time.Now().Before(MinDeadline(stream.lane.writeEnd, r.child.writeEnd)) ||
		stream.lane.closed || !r.interior.solventNested() || !r.entry.solventNested() {
		if err == nil {
			err = ErrJoinCapacity
		}
		r.unlock()
		join()
		clear(raw)
		return errors.Join(err, r.ctx.Err(), r.caller.Err(), f.Cancel())
	}
	outer := &paidFrameBudget{lane: r.child, left: f.left[2]}
	inner := &paidFrameBudget{lane: stream.lane, next: outer, left: f.left[1]}
	stream.lane.paidOutput = inner
	for i, p := range r.parents() {
		n := f.left[i+1]
		r.held[i+1] -= n
		p.joins.live -= n
		p.paidOutputHeld += n
	}
	r.debit(0, size)
	f.left[0] = 0
	r.unlock()

	n, err := stream.conn.Write(raw)
	clear(raw)
	if n != len(raw) && err == nil {
		err = io.ErrShortWrite
	}
	join()

	r.lock()
	defer r.unlock()
	stream.lane.paidOutput = nil
	for i, b := range []*paidFrameBudget{inner, outer} {
		p := b.lane.s
		p.joins.nested.data[0] += f.left[i+1] - b.left
		f.left[i+1] = b.left
		p.paidOutputHeld -= b.left
		p.joins.live += b.left
		r.held[i+1] += b.left
	}
	return f.finishLocked(false, errors.Join(err, r.ctx.Err(), r.caller.Err()))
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

	join := r.watchNested(stream.lane)
	header := stream.input[:ardp.HeaderSize]
	_, err := io.ReadFull(stream.conn, header)
	size := uint64(binary.BigEndian.Uint32(header[12:])) + ardp.HeaderSize
	if err == nil && (!ardp.ValidJoinHeader(header) || header[6] != ardp.KindBytes || binary.BigEndian.Uint32(header[8:]) != 1 || size > remaining) {
		err = errJoinFrame
	}
	if err == nil {
		_, err = io.ReadFull(stream.conn, stream.input[ardp.HeaderSize:size])
	}
	join()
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
		for i, p := range r.parents() {
			a := p.joins.nested
			slack := before[i+1] - after[i+1] - joinWire(size)[i+1]
			if a.match(size) != nil || slack > a.incoming {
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
