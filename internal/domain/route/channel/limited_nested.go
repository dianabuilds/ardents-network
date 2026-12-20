//go:build join_limits

package channel

import (
	"context"
	"errors"
	"math"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// Reserve disjoint possible incoming control alongside incoming data until
// the authenticated reader identifies the actual enclosing pieces. RESULT
// has two pieces. ACCEPT, grant, demand, EOF and CLOSE each have one.
func limitedIncoming(level int) uint64 {
	return joinWire(16400)[level] + joinWire(21)[level] + 12*(joinWire(24)[level]+joinWire(16)[level]) + joinWire(16)[level] + joinWire(17)[level]
}

// For an admitted role TLS stream claim only its original binding. A
// raw local leg still owns its one ordinary child reservation.
func (h *LimitedJoin) takeStream(q *Budget, end time.Time) (func(), error) {
	l := lowerFramingLane(h.conn)
	if l == nil {
		return q.HoldChild(joinQueues)
	}
	l.s.mu.Lock()
	a := l.s.joins.account(l)
	l.s.mu.Unlock()
	if a == nil || a.level != 1 || l.s.queues != q {
		return nil, ErrJoinCapacity
	}
	r := a.owner
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return nil, err
	}
	n := r.nested
	if n == nil || n.lane != l || n.holder {
		return nil, ErrJoinCapacity
	}
	original := n.conn.(interface{ NetConn() net.Conn }).NetConn()
	if h.conn != n.conn && h.conn != original || r.flow[0].active != nil || r.flow[1].active != nil ||
		r.held[0] != joinMaximum()[0]+paidControlReserve || !r.fits(0) || h.limit != r.gross ||
		end.After(n.lane.end) || end.After(r.child.end) {
		return nil, ErrJoinCapacity
	}
	for _, a := range n.accounts {
		if a.data != [2]uint64{} || a.incoming != joinPromise(joinWindow)[a.level] {
			return nil, ErrJoinCapacity
		}
	}
	// Transfer the dedicated account. Only the holder can now debit it or
	// expose an end. The parent's paid writer still owns every lower debit.
	h.parents, h.conn = r, n.conn
	n.stopHolder = h.cancel
	r.gross, r.held[0] = 0, 0
	r.flow = [2]joinDirection{}
	n.holder = true
	for _, a := range n.accounts {
		a.incoming += limitedIncoming(a.level)
		if a.shared {
			if a.level == 1 {
				a.lengths.minimum = joinMinimum + joinOverhead
			} else {
				r.entry.joins.dispatch.lengths.minimum = joinMinimum + 2*joinOverhead
			}
		}
	}
	return func() {
		r.lock()
		n.holder = false
		n.stopHolder = nil
		r.releaseJoined()
		r.unlock()
		<-r.done
	}, nil
}

// The plaintext and its header have a single owner. Reserve the complete
// projected work, then convert actual records through the ordinary writers.
func (h *LimitedJoin) output(raw []byte) FrameOutput {
	r := h.parents
	if r == nil {
		return h.writeSelected(raw)
	}
	n := r.nested
	size := uint64(len(raw))
	cost := joinWire(size)
	r.lock()
	if err := r.current(); err != nil {
		r.unlock()
		return FrameOutput{failure: err, unstarted: true}
	}
	for i, p := range r.parents() {
		p.joins.selected += cost[i+1]
	}
	r.unlock()
	err := r.waitNestedCredit(n.lane, size)
	err = errors.Join(err, h.current())
	r.lock()
	for i, p := range r.parents() {
		p.joins.selected -= cost[i+1]
	}
	err = errors.Join(err, r.current(), context.Cause(h.ctx))
	if err == nil && (!time.Now().Before(r.nestedWriteEnd(n.lane)) || n.lane.closed ||
		!r.interior.solventNested() || !r.entry.solventNested() || n.lane.paidOutput != nil ||
		r.held[1] < cost[1] || r.held[2] < cost[2]) {
		err = ErrJoinCapacity
	}
	if err != nil {
		r.unlock()
		return FrameOutput{failure: err, unstarted: true}
	}
	budget := r.takeNestedBudget(cost)
	r.unlock()
	out := h.writeSelected(raw)
	r.lock()
	if budget.left != cost[1] || budget.next.left != cost[2] {
		out.unstarted = false
	}
	if out.Err() == nil && !out.Unstarted() && context.Cause(h.ctx) == nil {
		r.observeNestedOutput(joinWire(size), size)
	}
	r.returnNestedBudget(budget, &cost, raw[6] != ardp.KindBytes)
	if out.Err() == nil && (cost[1] != 0 || cost[2] != 0) {
		out.failure = errJoinFrame
	}
	r.unlock()
	if out.Err() == nil && raw[6] == ardp.KindBytes {
		h.mu.Lock()
		r.lock()
		left := h.cover.Remaining(0)
		out.failure = r.releasePacking(left+size, size, false)
		r.unlock()
		h.mu.Unlock()
	}
	return out
}

// observeNestedOutput records a physically completed nested output frame.
// Parent lane payloads consumed the peer's returned CREDIT in ordered form.
// Called with the reservation and both parent locks held.
func (r *JoinReservation) observeNestedOutput(cost joinAmounts, size uint64) {
	if r.closed || r.retiring || r.released || r.ctx.Err() != nil || r.caller.Err() != nil {
		return
	}
	pieces := (size + joinPiece - 1) / joinPiece
	for i, a := range r.nested.accounts {
		if cost[i+1] > pieces*uint64(ardp.HeaderSize) {
			a.payload[0] += cost[i+1] - pieces*uint64(ardp.HeaderSize)
		}
	}
	for _, a := range r.nested.accounts {
		a.retireNestedCredits(true)
	}
	if m := r.entry.joins.dispatch; m != nil {
		if cost[2] > pieces*uint64(ardp.HeaderSize) {
			m.payload[0] += cost[2] - pieces*uint64(ardp.HeaderSize)
		}
		m.retireCredits(r.entry)
	}
}

// releaseNestedControl reclaims the enclosing parent coverage of one
// causally retired JOIN control obligation only from remaining free
// balance. Actual enclosing bytes and debits stay intact. Input obligations
// also return the classified role-control and input admission allowance.
func (r *JoinReservation) releaseNestedControl(size uint64, input bool) {
	if r == nil || r.nested == nil {
		return
	}
	r.lock()
	defer r.unlock()
	if r.nested == nil || r.closed || r.retiring || r.released || r.ctx.Err() != nil || r.caller.Err() != nil {
		return
	}
	wire := joinWire(size)
	for _, p := range r.parents() {
		if p.stopped || p.finishingRole || p.ctx.Err() != nil {
			return
		}
	}
	var costs [2]uint64
	for i := range r.nested.accounts {
		costs[i] = wire[i+1]
		if r.parents()[i].availableLocked() < costs[i] {
			return
		}
	}
	for i, p := range r.parents() {
		r.held[i+1] += costs[i]
		p.joins.live += costs[i]
		if input {
			a := r.nested.accounts[i]
			a.incoming += costs[i]
			if a.roleControl[1] >= costs[i] {
				a.roleControl[1] -= costs[i]
			} else {
				a.roleControl[1] = 0
			}
		}
	}
}

func (r *JoinReservation) settleLimitedInput(kind uint8, size, remaining uint64) error {
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return err
	}
	wire := joinWire(size)
	for i, a := range r.nested.accounts {
		if err := a.match(size); err != nil {
			return err
		}
		if kind != ardp.KindBytes {
			cost := wire[i+1]
			if a.roleControl[1]+cost > limitedIncoming(i+1) || a.data[1] < cost {
				return ErrJoinCapacity
			}
			a.data[1] -= cost
			a.roleControl[1] += cost
		}
	}
	if kind == ardp.KindBytes {
		return r.releasePacking(remaining, size, true)
	}
	return nil
}

func (r *JoinReservation) releasePacking(remaining, size uint64, input bool) error {
	if size > remaining {
		return errJoinFrame
	}
	before, after, cost := joinPromise(remaining), joinPromise(remaining-size), joinWire(size)
	var released [2]uint64
	for i, a := range r.nested.accounts {
		slack := before[i+1] - after[i+1] - cost[i+1]
		released[i] = slack
		if slack > r.held[i+1] || input && (slack > a.incoming || !a.coversPending(slack)) {
			return ErrJoinCapacity
		}
	}
	for i, a := range r.nested.accounts {
		slack := released[i]
		if input {
			a.incoming -= slack
		}
		r.held[i+1] -= slack
		a.lane.s.joins.live -= slack
	}
	return nil
}

// The same holder lock protects offer and grant. Grow all three promises
// together or keep the old ends. No account can restore a sibling's slots.
func (h *LimitedJoin) restore(i int, demand bool) error {
	r := h.parents
	gross := h.limit - h.used
	if r == nil {
		return h.cover.Restore(i, gross, demand)
	}
	left := h.cover.Remaining(i)
	if left > joinRefresh {
		return nil
	}
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return err
	}
	held := h.cover.Remaining(0) + h.cover.Remaining(1) + h.cover.Protected
	if h.cover.Position[i] > math.MaxUint64-joinWindow || held > gross {
		return ErrJoinCapacity
	}
	old := joinPromise(left)
	full := gross >= joinMaximum()[0]+paidControlReserve && r.parentsFit(0)
	free := joinAmounts{gross - held}
	for j, p := range r.parents() {
		if !p.solventNested() {
			return ErrJoinCapacity
		}
		free[j+1] = p.availableLocked()
	}
	fits := func(end uint64) bool {
		for j, n := range joinPromise(end) {
			if n-old[j] > free[j] {
				return false
			}
		}
		return true
	}
	next := uint64(joinWindow)
	if !full {
		if !demand || left >= joinMinimum {
			return nil
		}
		lo, hi := left, next-1
		for lo < hi {
			mid := lo + (hi-lo+1)/2
			if fits(mid) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		next = lo
		if next < joinMinimum {
			return ErrJoinCapacity
		}
	}
	if !fits(next) {
		return ErrJoinCapacity
	}
	for j, a := range r.nested.accounts {
		delta := joinPromise(next)[j+1] - old[j+1]
		r.held[j+1] += delta
		a.lane.s.joins.live += delta
		if i == 1 {
			a.incoming += delta
		}
	}
	h.cover.End[i] += next - left
	return nil
}
