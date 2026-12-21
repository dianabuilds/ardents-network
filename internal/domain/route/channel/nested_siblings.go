//go:build join_limits

package channel

import (
	"crypto/tls"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// An Entry record is opaque until the sole Interior reader validates its
// header. Keep lengths in physical order, never a child hint on the wire.
// Cost <=127 takes one byte, larger records take two. Every non-final
// piece covers 16256 plaintext bytes. A single piece needing two bytes
// covers at least 52. Thus floor(H/17) bytes suffice per child at each
// level, including a possible one-byte tail. Add both sets of 78 CREDITs.
const (
	nestedLocalReturns    = 96 * 20
	nestedEnclosedReturns = 78 * 58
	nestedPendingBytes    = 2 * (nestedPieces + 78)
	nestedSiblingBytes    = 2*nestedPieces + nestedPendingBytes
	// nestedEnclosingMaximum is the largest enclosing Entry BYTES frame an
	// ordinary sibling terminal can produce through the outer role TLS record
	// and the Entry header. It stays within the two-byte length encoding.
	nestedEnclosingMaximum = (16 << 10) - transport.TLS13RecordOverhead
)

// An ordered ring. In the holder profile two successive minimum data
// pieces use the otherwise invalid zero code. This leaves room for the
// bounded role controls even when a full window consists of tiny frames.
type nestedLengths struct {
	buf         []byte
	head, used  int
	minimum     byte
	lastMinimum bool
}

func (q *nestedLengths) index(offset int) int { return (q.head + offset) % len(q.buf) }

func (q *nestedLengths) push(cost uint64) bool {
	if cost == 0 || cost > nestedEnclosingMaximum {
		return false
	}
	small := cost == uint64(q.minimum)
	if small && q.lastMinimum && q.used > 0 {
		q.buf[q.index(q.used-1)] = 0
		q.lastMinimum = false
		return true
	}
	width := 1
	if cost >= 128 {
		width = 2
	}
	if width > len(q.buf)-q.used {
		return false
	}
	at := q.index(q.used)
	if width == 2 {
		q.buf[at] = 128 | byte(cost>>8)
		at = q.index(q.used + 1)
	}
	q.buf[at] = byte(cost)
	q.used += width
	q.lastMinimum = small
	return true
}

func (q *nestedLengths) take(cost uint64) bool {
	if q.used == 0 {
		return false
	}
	n := uint64(q.buf[q.head])
	if n == 0 {
		if q.minimum == 0 || cost != uint64(q.minimum) {
			return false
		}
		q.buf[q.head] = q.minimum
		return true
	}
	width := 1
	if n >= 128 {
		if q.used < 2 {
			return false
		}
		n = (n-128)<<8 | uint64(q.buf[q.index(1)])
		width = 2
	}
	if n != cost {
		return false
	}
	q.head = q.index(width)
	q.used -= width
	return true
}

// Guarded solely by the Entry session. Unassigned charges have already
// left live and entered used. Attribution never charges them a second time.
type nestedDispatch struct {
	lengths        nestedLengths
	data, enclosed uint64
	// After one local join, a late record may only use the parent's
	// free balance. Retain no retired queue, grant or child account.
	retiredID              uint32
	freeData, freeEnclosed uint64
	returns                [2]uint64
	sending                *nestedAccount
	drained                chan struct{}
	failed                 bool
	// Causal reuse of the shared Entry lane's own CREDIT frames.
	payload  [2]uint64
	credits  [2]nestedCreditRing
	restored uint64
	// single marks the one-side issuing Source dispatch. It classifies every
	// enclosing Entry record at the sole Interior reader, permits the
	// protected Stock sibling outside the JOIN accounts and keeps the
	// account's own CREDIT envelope instead of the shared two-side pool.
	single bool
}

// BindNestedSiblings requires two already established, quiescent TLS
// streams on distinct children of the very same reserved parents. Publish
// both or neither. No new OPEN, authority, window loan or denomination.
func (r *JoinReservation) BindNestedSiblings(first *tls.Conn, other *JoinReservation, second *tls.Conn) error {
	if r == nil || other == nil || r == other || r.self != r || other.self != other || !r.side || !other.side ||
		r.interior != other.interior || r.entry != other.entry || r.child != other.child || first == nil || second == nil ||
		!transport.RetainedTLSReady(r.interior.conn, joinPiece+joinOverhead) {
		return ErrJoinCapacity
	}
	var lanes [2]*Lane
	var writers [2]net.Conn
	for i, conn := range []*tls.Conn{first, second} {
		l := lowerFramingLane(conn)
		if l == nil || l.s != r.interior || l == lanes[0] {
			return ErrJoinCapacity
		}
		w, err := transport.RetainBoundedTLS(conn, joinPiece)
		if err != nil {
			return err
		}
		lanes[i], writers[i] = l, w
	}
	// Never wait for a competing reverse binding while holding a side.
	r.mu.Lock()
	defer r.mu.Unlock()
	if !other.mu.TryLock() {
		return ErrJoinCapacity
	}
	defer other.mu.Unlock()
	r.interior.mu.Lock()
	defer r.interior.mu.Unlock()
	r.entry.mu.Lock()
	defer r.entry.mu.Unlock()
	if r.interior.live != 2 || r.entry.live != 1 || r.interior.joins.nested != nil || r.entry.joins.nested != nil ||
		r.interior.joins.sides != 2 || !r.child.nestedIdle() ||
		(r.interior.forwardingLane != lanes[0] && r.interior.forwardingLane != lanes[1]) {
		return ErrJoinCapacity
	}
	sides := [2]*JoinReservation{r, other}
	for i, side := range sides {
		l := lanes[i]
		if err := side.current(); err != nil {
			return err
		}
		if !side.bindingMatches(l, true) || !side.freshNested() || !l.nestedIdle() || !l.forwardingChild || l.s.lanes[l.id] != l || !l.openEmitted || l.handshake ||
			(l.s.forwardingLane != l && (l.receiveWindow != Window || l.input.storage != nil && side.opening == nil)) {
			return ErrJoinCapacity
		}
	}
	var lengths []byte
	if r.opening != nil {
		if other.opening == nil || r.opening.group != other.opening.group {
			return ErrJoinCapacity
		}
		lengths = r.opening.group.outer.buf
	} else {
		if other.opening != nil || !r.interior.queues.reserve(nestedSiblingBytes) {
			return ErrJoinCapacity
		}
		lengths = make([]byte, nestedPendingBytes)
	}
	m := &nestedDispatch{lengths: nestedLengths{buf: lengths}}
	m.credits[0].floor = uint64(r.child.grantedInputLocked())
	m.credits[1].floor = uint64(r.child.credit)
	r.entry.joins.dispatch = m
	if r.opening != nil {
		r.entry.joins.dispatch.lengths.minimum = joinMinimum + 2*joinOverhead
	}
	for i, side := range sides {
		l := lanes[i]
		if l.s.forwardingLane != l && side.opening == nil {
			// The non-borrower's own 64 KiB are already in joinQueues.
			l.input.reserve(make([]byte, Window))
		}
		side.bindStream(l, writers[i], true)
		// Both local Entry CREDIT envelopes stay with that shared lane
		// through the last return. Their joint live amount does not change.
		side.held[2] -= 2 * nestedLocalReturns
	}
	return nil
}

// retireCredits reclaims one shared Entry own-CREDIT slot once ordered
// Entry payload consumed the grant and free balance restores its coverage.
// Caller holds Entry.mu.
func (m *nestedDispatch) retireCredits(entry *Session) {
	for dir := range 2 {
		for m.credits[dir].count > 0 {
			grant := m.credits[dir].front()
			witness := m.payload[1-dir]
			if witness < m.credits[dir].floor || witness-m.credits[dir].floor < grant {
				break
			}
			cost := uint64(nestedCreditWire)
			if entry.stopped || entry.finishingRole || entry.ctx.Err() != nil || entry.availableLocked() < cost {
				break
			}
			entry.joins.live += cost
			m.restored += cost
			m.credits[dir].popFront()
		}
	}
}

func (m *nestedDispatch) undoCredit(dir int) {
	if m.credits[dir].count != 0 {
		m.credits[dir].popBack()
	}
}

func (c *joinCapacity) account(l *Lane) *nestedAccount {
	if c.nested != nil && c.nested.lane == l {
		return c.nested
	}
	if c.second != nil && c.second.lane == l {
		return c.second
	}
	return nil
}

// Only the serialized Interior writer can enclose a return. Its outer
// owner is selected before the protected write, never inferred from data.
func (a *nestedAccount) selectEnclosed() {
	e := a.owner.entry
	e.mu.Lock()
	defer e.mu.Unlock()
	e.joins.dispatch.sending = a.owner.nested.accounts[1]
}

// The original setup envelope retains one 58-byte window announcement
// for a classified child whose peer has not yet lent its window. Access
// under Entry.mu. Its opaque length equals an enclosed ordinary CREDIT.
func (a *nestedAccount) pendingWindow() uint64 {
	if o := a.owner.opening; o != nil && !o.peerWindow {
		return 58
	}
	return 0
}

func (c *joinCapacity) acceptOuter(cost uint64) error {
	m := c.dispatch
	if m.failed {
		return errJoinFrame
	}
	// Unknown input first uses free balance after a child has joined.
	// Final classification can only release this charge from the active
	// promise if it belongs to that exact child.
	var free uint64
	if m.retiredID != 0 {
		free = min(cost, c.nested.lane.s.availableLocked())
	}
	if cost == 55 || cost == 58 {
		available := uint64(nestedEnclosedReturns+55) + c.nested.pendingWindow() - c.nested.enc[1] - c.nested.terminal[1]
		if c.second != nil {
			available += nestedEnclosedReturns + 55 + c.second.pendingWindow() - c.second.enc[1] - c.second.terminal[1]
		}
		if m.enclosed-m.freeEnclosed+cost-free > available {
			return ErrJoinCapacity
		}
	} else {
		available := c.nested.incoming
		if c.second != nil {
			available += c.second.incoming
		}
		minimum, maximum := uint64(2*joinOverhead+1), uint64(joinPiece+2*joinOverhead)
		if m.single {
			// One-side dispatch also carries the enclosing records of the
			// protected Stock sibling and Interior's own lane-zero controls.
			minimum, maximum = ardp.HeaderSize+joinOverhead, nestedEnclosingMaximum
		}
		if cost < minimum || cost > maximum || m.data-m.freeData+cost-free > available {
			return errJoinFrame
		}
	}
	if !m.lengths.push(cost) {
		return errJoinFrame
	}
	if cost == 55 || cost == 58 {
		m.enclosed += cost
		m.freeEnclosed += free
	} else {
		m.data += cost
		m.freeData += free
	}
	c.live -= cost - free
	return nil
}

// Interior.mu is already held. Acquire only the next lock in wire order.
// Match each encrypted frame to the next actual authenticated frame,
// including enclosed returns. An ambiguity retires the shared stream.
func (a *nestedAccount) classify(l *Lane, id uint32, kind uint8, cost uint64) error {
	e := a.owner.entry
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.joins.dispatch
	b := a.owner.nested.accounts[1]
	n := cost + joinOverhead
	if kind == ardp.KindBytes && (cost <= joinOverhead || cost > joinPiece+joinOverhead) {
		return errJoinFrame
	}
	if m.failed || !m.lengths.take(n) {
		return errJoinFrame
	}
	pending, free := &m.data, &m.freeData
	if kind == ardp.KindCredit || kind == ardp.KindForwardingCredit || kind == ardp.KindClose {
		if kind != ardp.KindClose && n != 58 || kind == ardp.KindClose && n != 55 {
			return errJoinFrame
		}
		pending, free = &m.enclosed, &m.freeEnclosed
	}
	if n > *pending {
		return errJoinFrame
	}
	if l != a.lane {
		if id == 0 || id != m.retiredID || (l != nil && !l.closed) || *free < n {
			return errJoinFrame
		}
		*free -= n
	} else {
		if kind == ardp.KindClose {
			if b.terminal[1] != 0 {
				return errJoinFrame
			}
			b.terminal[1] = n
		} else if kind == ardp.KindForwardingCredit {
			o := b.owner.opening
			if b.pendingWindow() != n || l.sendWindow != Window || o.control+n > setupControl {
				return errJoinFrame
			}
			o.peerWindow = true
			o.control += n
			e.joins.setupSpent += n
		} else if kind == ardp.KindCredit {
			if b.enc[1]+n > nestedEnclosedReturns {
				return errJoinFrame
			}
			b.enc[1] += n
			b.enclosed[1] += n
			b.control[1] += n
		} else {
			if n > b.incoming {
				return errJoinFrame
			}
			b.incoming -= n
			b.data[1] += n
		}
		// Consume already converted promises first. Return any excess free
		// cover to the parent without a second physical debit.
		restore := n - min(n, *pending-*free)
		e.joins.live -= restore
		*free -= restore
		if kind != ardp.KindForwardingCredit {
			b.owner.held[2] -= n
		}
	}
	*pending -= n
	if m.data+m.enclosed == 0 && m.drained != nil {
		close(m.drained)
		m.drained = nil
	}
	return nil
}

// classifyOrdinary matches one enclosing Entry record to an authenticated
// Interior frame that does not belong to the JOIN reservation. The coverage
// consumed at receipt returns only from remaining free balance; the actual
// Entry and Interior debits remain ordinary traffic on those parents.
func (a *nestedAccount) classifyOrdinary(kind uint8, cost uint64) error {
	e := a.owner.entry
	e.mu.Lock()
	defer e.mu.Unlock()
	c := &e.joins
	m := c.dispatch
	if m == nil || m.failed || m.retiredID != 0 {
		return errJoinFrame
	}
	n := cost + joinOverhead
	if n < ardp.HeaderSize+joinOverhead || n > nestedEnclosingMaximum {
		return errJoinFrame
	}
	pending := &m.data
	if n == 55 || n == 58 {
		pending = &m.enclosed
	}
	if n > *pending {
		return errJoinFrame
	}
	if e.stopped || e.finishingRole || e.ctx.Err() != nil || e.availableLocked() < n {
		m.failed = true
		return ErrJoinCapacity
	}
	if !m.lengths.take(n) {
		return errJoinFrame
	}
	c.live += n
	*pending -= n
	if m.data+m.enclosed == 0 && m.drained != nil {
		close(m.drained)
		m.drained = nil
	}
	return nil
}

// No particular side can relinquish coverage while already charged
// records are awaiting classification. Never wait under accounting locks.
func (r *JoinReservation) waitUnclassified() bool {
	m := r.entry.joins.dispatch
	if m == nil || m.data+m.enclosed == 0 {
		return false
	}
	if r.interior.stopped || r.interior.ctx.Err() != nil {
		// There is no longer a reader to identify these charges. Keep used
		// intact. Reconcile only against retiring inbound cover, once.
		m.failed = true
		a := r.nested.accounts[1]
		m.data -= m.freeData
		m.enclosed -= m.freeEnclosed
		m.freeData, m.freeEnclosed = 0, 0
		data := min(a.incoming, m.data)
		enclosed := min(nestedEnclosedReturns+55-a.enc[1]-a.terminal[1], m.enclosed)
		r.held[2] -= data + enclosed
		m.data -= data
		m.enclosed -= enclosed
		// A stopped decoder cannot attribute this last prepaid announcement.
		// The physical debit survives even if its original child never sees it.
		if n := min(a.pendingWindow(), m.enclosed); n != 0 {
			m.enclosed -= n
			a.owner.opening.peerWindow = true
			r.entry.joins.setupSpent += n
		}
		return false
	}
	if m.drained == nil {
		m.drained = make(chan struct{})
	}
	r.nested.awaitingCredit = true
	go func(done <-chan struct{}) {
		select {
		case <-done:
		case <-r.interior.ctx.Done():
		}
		r.lock()
		defer r.unlock()
		r.nested.awaitingCredit = false
		r.releaseJoined()
	}(m.drained)
	return true
}

// Drop only the joined child's own holds. Shared input witnesses and
// the combined standalone CREDIT pool last until the final return.
func (r *JoinReservation) unbindNested() uint64 {
	n := r.nested
	for _, p := range r.parents() {
		c := &p.joins
		if c.nested.owner == r {
			c.nested = c.second
		}
		c.second = nil
	}
	r.nested = nil
	c := &r.entry.joins
	m := c.dispatch
	if m == nil {
		return nestedReceipts
	}
	if m.sending == n.accounts[1] {
		m.sending = nil
	}
	if l := n.lane; l.receiveWindow == Window && l.input.storage != nil {
		l.releaseQueuedLocked(uint64(l.input.size()))
		clear(l.input.storage)
		l.input = laneInput{}
	}
	if c.nested != nil {
		m.retiredID = n.lane.id
		return nestedPieces
	}
	if m.single {
		// One-side dispatch keeps the account's own CREDIT envelope and its
		// existing opening receipt accounting; no shared pool is returned.
		c.dispatch = nil
		return 0
	}
	c.live -= 4*nestedLocalReturns - m.returns[0] - m.returns[1] + m.restored
	c.dispatch = nil
	return nestedPieces + nestedPendingBytes
}

// Under both parent locks, do not release packing slack from an
// unclassified Entry debit before the matching Interior record arrives.
func (a *nestedAccount) coversPending(slack uint64) bool {
	c := &a.lane.s.joins
	m := c.dispatch
	if m == nil {
		return true
	}
	available := c.nested.incoming
	if c.second != nil {
		available += c.second.incoming
	}
	return m.data-m.freeData <= available-slack
}
