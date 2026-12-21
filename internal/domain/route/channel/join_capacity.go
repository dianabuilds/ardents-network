//go:build join_limits

package channel

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

const (
	joinWindow  = 256 << 10
	joinRefresh = joinWindow / 2
	joinPiece   = 16256
	// JoinPieceBytes is the largest JOIN plaintext piece carried by one
	// bounded role TLS record on an isolated nested stream.
	JoinPieceBytes   = joinPiece
	joinOverhead     = ardp.HeaderSize + transport.TLS13RecordOverhead
	joinMinimum      = ardp.HeaderSize + 1
	joinWatermark    = 16 << 20
	joinControl      = 64 << 10
	parentProtection = paidControlReserve + 2<<20

	// The two Forwarding windows and parent control queues already belong
	// to the Prefix. Add the frame and TLS inputs, and the Entry output
	// for independent Interior control. No subtraction for a future loan.
	parentInputs = 2*(16400+16384) + 16400
	stockQueues  = 204896
	joinQueues   = (128 << 10) + ardp.HeaderSize + 2*16384 + 65552 + 2*16400 + 65536
)

var ErrJoinCapacity = errors.New("route JOIN coverage unavailable")

// nestedOutputPending records causal payload and credit retirement for one
// non-paid nested output frame. It is fixed on the owning Session's
// joinCapacity and committed only after the physical write succeeds.
type nestedOutputPending struct {
	valid    bool
	account  *nestedAccount
	dispatch *nestedDispatch
	owner    *JoinReservation
	amount   uint64
	retire   bool
}

// One per original physical Session. live includes selected once. Only
// selected counts against the live refill trigger. Guarded by Session.mu.
type joinCapacity struct {
	opening             *joinOpeningGroup
	setupSpent          uint64
	nested, second      *nestedAccount
	dispatch            *nestedDispatch
	peer                *Session
	live, selected      uint64
	users, sides, stock uint32
	pendingNestedOutput nestedOutputPending
}

func (c *joinCapacity) reserved() uint64      { return c.live }
func (c *joinCapacity) stockCount() uint32    { return c.stock }
func (c *joinCapacity) pendingOutput() uint64 { return c.selected }

// Index 0 is the dedicated side, 1 Interior and 2 Entry. Products are
// bounded by one 256 KiB window, never a cumulative stream position.
type joinAmounts [3]uint64

func joinPromise(left uint64) joinAmounts {
	return joinAmounts{left, (55*left + 16) / 17, (93*left + 16) / 17}
}

func joinWire(size uint64) joinAmounts {
	extra := ((size + joinPiece - 1) / joinPiece) * joinOverhead
	return joinAmounts{size, size + extra, size + 2*extra}
}

func joinMaximum() joinAmounts {
	h := joinPromise(joinWindow)
	i := 50 + (h[1]+joinControl+32767)/32768
	e := 50 + (h[2]+joinControl+58*i+32767)/32768
	return joinAmounts{2*h[0] + joinControl, 2*h[1] + joinControl + 2*20*i, 2*h[2] + joinControl + 2*(58*i+20*e)}
}

// JoinReservation belongs to one attempted physical generation. Until
// presentation, gross is the checked denomination projection, not a right
// to spend. The parent ledgers and queue are the actual Prefix owners.
type JoinReservation struct {
	opening                                 *joinOpening
	nested                                  *nestedStream
	done                                    chan struct{}
	mu                                      sync.Mutex
	self                                    *JoinReservation
	interior, entry                         *Session
	child                                   *Lane
	ctx, caller                             context.Context
	stock, side, closed, retiring, released bool
	gross                                   uint64
	held                                    joinAmounts
	flow                                    [2]joinDirection
	feedback                                joinFeedback
}

func (r *JoinReservation) lock() {
	r.mu.Lock()
	r.interior.mu.Lock()
	r.entry.mu.Lock()
}

func (r *JoinReservation) unlock() {
	r.entry.mu.Unlock()
	r.interior.mu.Unlock()
	r.mu.Unlock()
}

func (r *JoinReservation) parents() [2]*Session { return [2]*Session{r.interior, r.entry} }

func (r *JoinReservation) current() error {
	if r.closed || r.child.closed || r.child.finished || r.child.outputEOF || r.child.eof ||
		r.entry.lanes[r.child.id] != r.child || r.entry.forwardingLane != r.child {
		return net.ErrClosed
	}
	if err := errors.Join(r.ctx.Err(), r.caller.Err()); err != nil {
		return err
	}
	now := time.Now()
	if !now.Before(r.child.end) {
		return context.DeadlineExceeded
	}
	for _, s := range r.parents() {
		if s.stopped || s.finishingRole || s.ctx.Err() != nil || !now.Before(s.end) || s.forwardingReceive == nil {
			return net.ErrClosed
		}
	}
	return nil
}

// Externally selected work has no claim on this envelope. Include it at
// both admission tests. Gross can subsequently drop below the maximum
// without revoking already covered work.
// PreserveWholeWrites makes each subsequent write wait for enough current
// credit to emit its complete bounded record in one frame. Only the isolated
// JOIN profile calls it, for the accepted outer lane under a role TLS stream.
func (l *Lane) PreserveWholeWrites() {
	if l == nil || l.s == nil {
		return
	}
	l.s.mu.Lock()
	l.wholeWrites = true
	l.s.mu.Unlock()
}

// parentControlOutput marks the enclosing Interior parent's lane-zero refill
// ADMIT and ACCEPT as control so their wrapped Entry records are classified
// without counting against the JOIN reservation.
func (c *joinCapacity) parentControlOutput(l *Lane, f ardp.Frame) bool {
	if l == nil || f.Lane != 0 {
		return false
	}
	return f.Kind == ardp.KindAccept || f.Kind == ardp.KindAdmit && l.refill != nil
}

// siblingOutput reports whether l is an ordinary sibling terminal on the
// enclosing Interior session whose Entry records use ordinary accounting
// outside the JOIN reservation. Only the reserved Stock slot may open such a
// child while the reservation is live.
func (c *joinCapacity) siblingOutput(l *Lane, kind uint8) bool {
	return c != nil && c.nested != nil && c.stock != 0 && l != nil && l.id != 0 &&
		!c.nestedLane(l) && !c.setupLane(l)
}

func (r *JoinReservation) fits(extra uint32) bool {
	m := joinMaximum()
	if r.side && (r.gross < paidControlReserve+m[0] || r.gross > 64<<20) {
		return false
	}
	return r.parentsFit(extra)
}

func (r *JoinReservation) parentsFit(extra uint32) bool {
	m := joinMaximum()
	for i, s := range r.parents() {
		n := s.joins.sides + extra
		if n > 3 {
			return false
		}
		bound := uint64(parentProtection) + uint64(n)*m[i+1]
		// Each active nested ticket belongs to a side already in M.
		// Inspect the physical budgets themselves under this Session lock.
		uncovered := s.outputHeldLocked()
		for _, a := range []*nestedAccount{s.joins.nested, s.joins.second} {
			if a != nil && a.output != nil {
				uncovered -= a.output.left
			}
		}
		if s.joins.nestedLane(s.active) || s.joins.setupLane(s.active) {
			uncovered -= s.selectedOutputCharge
		}
		if s.used > s.limit || s.limit-s.used > 64<<20 || bound > joinWatermark || uncovered > joinWatermark-bound ||
			s.limit-s.used < bound+uncovered {
			return false
		}
	}
	return true
}

// ReserveJoin holds both directions. An issuing Source also needs its
// protected Stock terminal, even with no current purchase pending.
func (s *Session) ReserveJoin(ctx, caller context.Context, entry *Session, child *Lane, allowance uint64, issuing bool) (*JoinReservation, error) {
	return s.reserveJoinPath(ctx, caller, entry, child, allowance, true, issuing, nil)
}

// ReserveJoinStock protects only the actual issuing Source. A Responder
// never charges its payload there, even during replacement.
func (s *Session) ReserveJoinStock(ctx, caller context.Context, entry *Session, child *Lane) (*JoinReservation, error) {
	return s.reserveJoinPath(ctx, caller, entry, child, 0, false, true, nil)
}

func (s *Session) reserveJoinPath(ctx, caller context.Context, entry *Session, child *Lane, allowance uint64, side, stock bool, opening *joinOpening) (*JoinReservation, error) {
	if ctx == nil || caller == nil || s == nil || entry == nil || s == entry || child == nil || child.s != entry ||
		s.queues == nil || s.queues != entry.queues || lowerFramingLane(s.conn) != child || lowerFramingLane(entry.conn) != nil {
		return nil, ErrJoinCapacity
	}
	// Project immutable capacities outside the account locks. A lower
	// writer unable to carry a whole piece cannot support this price.
	if child.RecordWriteLimit() < joinPiece+2*joinOverhead-ardp.HeaderSize ||
		transport.TLSWriteLimit(s.conn) < joinPiece+joinOverhead {
		return nil, ErrJoinCapacity
	}
	r := &JoinReservation{opening: opening, ctx: ctx, caller: caller, entry: entry, interior: s, child: child, stock: stock, side: side, gross: allowance}
	r.self = r
	r.done = make(chan struct{})
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return nil, err
	}
	// This slice admits no unpriced sibling on either parent.
	if entry.live != 1 || s.live != 0 || s.nodeCarrier || entry.nodeCarrier || s.dedicated || entry.dedicated ||
		entry.joins.peer != nil && entry.joins.peer != s || s.joins.peer != nil && s.joins.peer != entry {
		return nil, ErrJoinCapacity
	}
	var extra uint32
	if side {
		extra = 1
		r.held = joinMaximum()
		r.held[0] += paidControlReserve
		for i := range r.flow {
			r.flow[i].offer = joinWindow
			r.flow[i].allowed = joinWindow
		}
	}
	var witnessBytes uint64
	if opening != nil {
		if !r.canClassify() {
			return nil, ErrJoinCapacity
		}
		witnessBytes = nestedReceipts
		if s.joins.opening != nil {
			witnessBytes = nestedSiblingBytes - nestedReceipts
		}
	} else if side && s.joins.opening != nil {
		return nil, ErrJoinCapacity
	}
	if !r.fits(extra) || !r.claimQueues(witnessBytes) {
		return nil, ErrJoinCapacity
	}
	for i, p := range r.parents() {
		a := &p.joins
		if a.users == 0 {
			a.peer = r.parents()[1-i]
			a.live = parentProtection
		}
		a.users++
		a.sides += extra
		if stock {
			a.stock++
		}
		a.live += r.held[i+1]
	}
	if opening != nil {
		r.registerOpening(witnessBytes)
	}
	return r, nil
}

// Count the original parent inputs only once. The issuing slot and JOIN
// each need a terminal channel and lower child. JOIN also needs lane 1.
func (r *JoinReservation) queueDelta(last uint32) (bytes uint64, channels, children uint32) {
	if r.interior.joins.users == last {
		bytes += parentInputs
	}
	if r.stock && r.interior.joins.stock == last {
		bytes += stockQueues
		channels++
		children++
	}
	if r.side {
		bytes += joinQueues
		channels++
		children += 2
	}
	return
}

func (r *JoinReservation) claimQueues(witnessBytes uint64) bool {
	q := r.interior.queues
	q.mu.Lock()
	defer q.mu.Unlock()
	b, c, l := r.queueDelta(0)
	b += witnessBytes
	if q.maximum != 4<<20 || q.channels < 2 || q.channels+c > 1024 || q.children+l > 1024 || !q.fitsLocked(b, 0) {
		return false
	}
	q.used += b
	q.channels += c
	q.children += l
	q.bytesMetric.Increase(b)
	q.channelsMetric.Add(int64(c))
	q.childrenMetric.Add(int64(l))
	return true
}

// Release seals first. Outstanding tickets keep their exact obligations
// until the last actor returns. A second release cannot touch a successor.
func (r *JoinReservation) Release() {
	if r == nil || r.self != r {
		return
	}
	r.lock()
	r.closed = true
	r.retiring = true
	r.retireOpening()
	var stop context.CancelCauseFunc
	if r.nested != nil && !r.released {
		stop = r.nested.stopHolder
	}
	r.unlock()
	if stop != nil {
		stop(net.ErrClosed)
	}
	r.lock()
	defer r.unlock()
	if r.nested != nil && !r.released {
		r.stopNestedLocked(net.ErrClosed)
	}
	r.releaseJoined()
}

// ReleaseJoined keeps dependent Stock protected until both actors return.
// No wait holds a session, queue or reservation lock.
func (r *JoinReservation) ReleaseJoined() {
	if r != nil && r.self == r {
		r.Release()
		<-r.done
	}
}

func (r *JoinReservation) releaseJoined() {
	if !r.retiring || r.released || r.flow[0].active != nil || r.flow[1].active != nil {
		return
	}
	if r.opening != nil && (r.opening.busy || r.opening.joining || r.opening.watching) {
		return
	}
	if r.nested != nil && (r.nested.holder || !r.nested.interruptDone || r.joiningCredit()) {
		return
	}
	r.released = true
	b, c, l := r.queueDelta(1)
	if r.nested != nil {
		witness := r.unbindNested()
		if r.opening == nil {
			b += witness
		}
	}
	if r.opening != nil {
		b += r.releaseOpening()
	}
	for i, p := range r.parents() {
		a := &p.joins
		a.live -= r.held[i+1]
		a.users--
		if r.side {
			a.sides--
		}
		if r.stock {
			a.stock--
		}
		if a.users == 0 {
			a.live -= parentProtection - a.setupSpent
			a.setupSpent = 0
			a.peer = nil
		}
		p.signalPaidOutputLocked()
	}
	q := r.interior.queues
	q.mu.Lock()
	q.releaseLocked(b)
	q.channels -= c
	q.children -= l
	q.channelsMetric.Add(-int64(c))
	q.childrenMetric.Add(-int64(l))
	q.mu.Unlock()
	close(r.done)
}
