//go:build join_limits

package channel

import (
	"context"
	"errors"
	"math"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// These attempts share the original Interior and Entry. Membership changes
// only under both session locks. No new member can join after the first OPEN.
type joinOpeningGroup struct {
	sendingCost    uint64
	chargedOuter   uint64
	drained        chan struct{}
	retiredID      uint32
	sides          [2]*JoinReservation
	frozen, paired bool
	bytes          uint64
	outer          nestedLengths
	pending        uint64
	sending        *joinOpening
	returns        [2][2]uint64 // level, direction
	private        [2][]byte
}

type joinOpening struct {
	cancel                           context.CancelFunc
	watching                         bool
	handed, peerWindow               bool
	finished                         chan struct{}
	readDone                         chan struct{}
	closeErr                         error
	target                           ardp.Open
	group                            *joinOpeningGroup
	lane                             *Lane
	index                            int
	setup                            [2]setupDirection
	control, attributed              uint64
	busy, attempted, joining, joined bool
}

type setupDirection struct {
	bytes, pieces uint64
}

// ReserveJoinTarget fixes the original recipient before any child credit.
// Its one OPEN always emits the Endpoint form, even on a Node-capable build.
func (s *Session) ReserveJoinTarget(ctx, caller context.Context, entry *Session, child *Lane, allowance uint64, issuing bool, target ardp.Open) (*JoinReservation, error) {
	if target.Purpose != uint8(ardp.PurposeDataJoin) || target.Deadline.Nanosecond() != 0 {
		return nil, ErrJoinCapacity
	}
	parsed, err := ardp.DecodeOpen(ardp.EncodeOpen(target, false))
	if err != nil || !parsed.Deadline.Equal(target.Deadline) || !time.Now().Before(parsed.Deadline) ||
		s == nil || !transport.RetainedTLSReady(s.conn, joinPiece+joinOverhead) {
		return nil, ErrJoinCapacity
	}
	return s.reserveJoinPath(ctx, caller, entry, child, allowance, true, issuing, &joinOpening{target: parsed})
}

func (r *JoinReservation) canClassify() bool {
	s, e := r.interior, r.entry
	if r.opening.target.Deadline.After(MinDeadline(s.end, r.child.end)) ||
		!time.Now().Before(r.opening.target.Deadline) || s.relay.enabled || s.joinReceiveLane != nil || s.open != nil || e.open != nil {
		return false
	}
	g := s.joins.opening
	if g == nil {
		return s.joins.sides == 0 && e.joins.opening == nil && s.joins.setupSpent == 0 && e.joins.setupSpent == 0
	}
	return g == e.joins.opening && !g.frozen && g.sides[0] != nil && g.sides[1] == nil && s.joins.sides == 1
}

func (r *JoinReservation) registerOpening(witness uint64) {
	g := r.interior.joins.opening
	if g == nil {
		g = new(joinOpeningGroup)
		r.interior.joins.opening, r.entry.joins.opening = g, g
	} else {
		g.paired = true
		r.opening.index = 1
	}
	g.bytes += witness
	r.opening.group = g
	g.sides[r.opening.index] = r
}

// The queue slots belong to the reservation until its joined release,
// including when parent Close reaches child finish before the opener.
func (c *joinCapacity) ownsChild(l *Lane) bool {
	if c.opening != nil {
		for _, r := range c.opening.sides {
			if r != nil && r.opening.lane == l {
				return true
			}
		}
	}
	return false
}

func (r *JoinReservation) releaseOpening() uint64 {
	o := r.opening
	g := o.group
	g.sides[o.index] = nil
	if o.lane != nil {
		g.retiredID = o.lane.id
	}
	g.private[o.index] = nil
	if g.sides == [2]*JoinReservation{} {
		r.interior.joins.opening, r.entry.joins.opening = nil, nil
		g.outer = nestedLengths{}
		return g.bytes
	}
	g.frozen = true
	g.bytes -= nestedPieces
	return nestedPieces
}

func (g *joinOpeningGroup) freeze() {
	if g.frozen {
		return
	}
	g.frozen = true
	if g.paired {
		g.outer.buf = make([]byte, nestedPendingBytes)
		for i := range g.private {
			g.private[i] = make([]byte, nestedPieces)
		}
	} else {
		g.private[0] = make([]byte, 2*nestedPieces)
		g.outer.buf = make([]byte, 2*nestedPieces)
	}
}

// OpenTarget allocates only under this original generation. The OPEN turn,
// writer and window announcement are the same ones used by Session.Open.
func (r *JoinReservation) OpenTarget() (lane *Lane, result error) {
	if r == nil || r.self != r || r.opening == nil {
		return nil, ErrJoinCapacity
	}
	o, s := r.opening, r.interior
	end := MinDeadline(o.target.Deadline, time.Now().Add(10*time.Second))
	r.lock()
	if err := r.current(); err != nil {
		r.unlock()
		return nil, err
	}
	if o.attempted {
		r.unlock()
		return nil, ErrJoinCapacity
	}
	o.busy, o.attempted = true, true
	life, cancel := context.WithCancel(r.ctx)
	o.cancel, o.watching = cancel, true
	// Release also wakes a caller waiting for the serialized OPEN turn.
	go func() {
		select {
		case <-life.Done():
		case <-r.caller.Done():
		}
		r.Release()
		r.lock()
		o.watching = false
		r.releaseJoined()
		r.unlock()
	}()
	r.unlock()
	defer func() {
		r.lock()
		o.busy = false
		r.releaseJoined()
		r.unlock()
		if result != nil {
			r.ReleaseJoined()
			result = errors.Join(result, o.closeErr)
		}
	}()
	if err := s.waitOpening(life, r.caller, end); err != nil {
		return nil, err
	}
	defer func() { <-s.opening }()
	body := ardp.EncodeOpen(o.target, false)
	r.lock()
	if err := errors.Join(r.current(), s.openingCurrent(r.ctx, r.caller, end)); err != nil {
		r.unlock()
		return nil, err
	}
	// On these covered parents only the prepared sides can send setup.
	// Keep enough original Entry credit for their entire outgoing setup
	// and outstanding returns before taking the Interior writer.
	neededCredit := uint32(setupMaximum + setupReturns*58)
	if o.group.paired {
		neededCredit += setupMaximum
	}
	if r.child.credit < neededCredit || s.next == 0 || s.live >= workChildren || !r.fits(0) || !s.solventNested() || !r.entry.solventNested() {
		r.unlock()
		return nil, ErrJoinCapacity
	}
	o.group.freeze()
	if o.group.private[o.index] == nil || o.group.paired && (o.group.sides[0] == nil || o.group.sides[1] == nil) {
		r.unlock()
		return nil, ErrJoinCapacity
	}
	o.finished = make(chan struct{})
	l := s.newLaneLocked(s.next)
	o.lane = l
	// The original role owner ends the ordinary 4 KiB pending TLS phase
	// with BeginRole after the authenticated handshake.
	l.handshake = true
	l.openEnd, l.caller = end, r.caller
	// Seal the allocator after its last representable classified ID.
	if s.next == math.MaxUint32 {
		s.next = 0
	} else {
		s.next += 2
	}
	s.prepareForwardingChildLocked(l, body)
	if l.receiveWindow == Window {
		l.input.reserve(make([]byte, Window))
	}
	r.unlock()
	l, err := s.emitOpen(life, r.caller, l, body, o.target.Deadline)
	r.lock()
	err = errors.Join(err, r.current())
	if err == nil && (!r.fits(0) || !time.Now().Before(end) || l.closed || l.finished) {
		err = ErrJoinCapacity
	}
	if err == nil {
		o.handed = true
	}
	r.unlock()
	if err != nil {
		r.Release()
		return nil, err
	}
	return l, nil
}

func (r *JoinReservation) retireOpening() {
	o := r.opening
	if o != nil && o.cancel != nil {
		o.cancel()
	}
	if o == nil || o.lane == nil || o.joined || o.joining {
		return
	}
	o.joining = true
	wait := o.handed && r.nested == nil
	done := o.finished
	o.lane.stopLocked(net.ErrClosed)
	go func() {
		err := o.lane.Close()
		// The owner that received an unbound Lane joins its TLS setup
		// goroutine and calls Finish. Parent Close can finish the framing
		// ID earlier without returning this upper actor's memory.
		if wait && done != nil {
			<-done
		}
		o.lane.FinishDiscardInput()
		r.lock()
		if o.lane.input.reading {
			o.readDone = make(chan struct{})
			done := o.readDone
			r.unlock()
			<-done
			r.lock()
		}
		g := o.group
		if r.nested == nil && g.pending != 0 && !r.interior.stopped {
			if g.drained == nil {
				g.drained = make(chan struct{})
			}
			drained := g.drained
			r.unlock()
			select {
			case <-drained:
			case <-r.interior.ctx.Done():
			}
			r.lock()
		}
		o.closeErr = err
		if r.nested == nil && o.lane.receiveWindow == Window {
			// Ordinary Finish can leave unread bytes in this prepaid base.
			// Return their queue charge before dropping the joined storage.
			l := o.lane
			l.releaseQueuedLocked(uint64(l.input.size()))
			l.input = laneInput{}
			r.interior.detachFinishedLaneLocked(l)
		}
		o.joined, o.joining = true, false
		r.releaseJoined()
		r.unlock()
	}()
}

func (r *JoinReservation) bindingMatches(l *Lane, paired bool) bool {
	o := r.opening
	return o == nil || o.lane == l && o.attempted && !o.busy && o.group.paired == paired &&
		o.group.outer.used == 0 && o.group.sending == nil && time.Now().Before(o.target.Deadline)
}

// Explicit owner Finish and the sole physical reader signal independently.
// Parent Close can win the live-child race without faking a caller return.
func (c *joinCapacity) openingFinished(l *Lane, reader bool) {
	if c.opening == nil {
		return
	}
	for _, r := range c.opening.sides {
		if r == nil || r.opening.lane != l {
			continue
		}
		o := r.opening
		if reader {
			if o.readDone != nil {
				close(o.readDone)
				o.readDone = nil
			}
		} else if o.finished != nil {
			close(o.finished)
			o.finished = nil
		}
	}
}
