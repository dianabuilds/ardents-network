//go:build join_limits

package channel

import (
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// At most floor(H/17) pieces in the initial flight, even if every
// JOIN body is one byte. Each parent keeps only actual framed lengths.
// A TLS reader can read ahead before the JOIN header is authenticated.
const nestedPieces = joinWindow / joinMinimum
const nestedReceipts = 2 * 2 * nestedPieces

// Returned CREDIT coverage is reusable only after ordered data proves the
// peer consumed the grant. At H=256 KiB rI=78 and rE=96; both fit below.
const nestedCreditSlots = 96
const nestedCreditWire = ardp.HeaderSize + 4

type nestedCreditRing struct {
	amount      [nestedCreditSlots]uint64
	head, count uint8
	floor       uint64 // witness already spent by retired grants
}

func (q *nestedCreditRing) push(amount uint64) bool {
	if q.count == nestedCreditSlots {
		return false
	}
	q.amount[(int(q.head)+int(q.count))%nestedCreditSlots] = amount
	q.count++
	return true
}

func (q *nestedCreditRing) popBack() {
	if q.count == 0 {
		return
	}
	q.count--
	q.amount[(int(q.head)+int(q.count))%nestedCreditSlots] = 0
}

func (q *nestedCreditRing) front() uint64 {
	return q.amount[q.head]
}

func (q *nestedCreditRing) popFront() {
	q.floor += q.front()
	q.amount[q.head] = 0
	q.head = uint8((int(q.head) + 1) % nestedCreditSlots)
	q.count--
}

// One account under that parent's Session.mu. No call back up the
// nesting from a reader or writer holding the lower lock. The holder
// takes both locks in wire order to validate and settle a whole frame.
type nestedAccount struct {
	output   *paidFrameBudget
	envelope []byte
	owner    *JoinReservation
	lane     *Lane
	level    int
	incoming uint64
	shared   bool
	lengths  nestedLengths
	// Actual debits including CREDIT. Direction 0 sends, 1 receives.
	data, control, roleControl [2]uint64
	// Keep local and enclosed returns disjoint at Entry.
	enclosed, terminal [2]uint64
	// Causal CREDIT reuse. payload counts complete data bodies consumed or
	// emitted since binding; credits holds returned grants in order.
	payload [2]uint64
	credits [2]nestedCreditRing
	enc     [2]uint64 // Entry enclosed Interior CREDIT still covered
}

func (c *joinCapacity) nestedLane(l *Lane) bool {
	return c.account(l) != nil
}

// The selected JOIN owns one enclosing BYTES buffer per level. Shared
// Entry can carry either child, so match the exact paid turn, not just
// the lane. Session.mu protects selection. Lane.writeMu retains the
// envelope until the synchronous lower write returns and clears it.
func (c *joinCapacity) enclosingOutput(l *Lane) []byte {
	if l.paidOutput == nil {
		return nil
	}
	for _, a := range []*nestedAccount{c.nested, c.second} {
		if a != nil && a.lane == l && a.output == l.paidOutput {
			if a.envelope == nil {
				a.envelope = make([]byte, ardp.HeaderSize+ardp.MaximumBodySize)
			}
			return a.envelope
		}
	}
	return nil
}

// Entry's own lane CLOSE is ordinary parent traffic. The backed Interior
// CLOSE reaches Entry as BYTES containing a protected 55-byte enclosure.
func (c *joinCapacity) entryClose(l *Lane) bool {
	a := c.account(l)
	return a != nil && a.level == 2
}

// convertNested removes exactly the charge that the ordinary Session
// will debit. A selected payload already moved to paidOutputHeld, so
// its lower writer checks the actual amount without taking money twice.
func (c *joinCapacity) convertNested(l *Lane, id uint32, kind uint8, cost uint64, input bool, credit uint64) (bool, error) {
	if kind == ardp.KindClose && c.entryClose(l) {
		return false, nil
	}
	if input && l == nil && c.opening != nil && c.nested == nil {
		return c.lateSetup(id, kind, cost)
	}
	if c.setupLane(l) {
		return c.consumeSetup(l, kind, cost, input)
	}
	if input && c.nested != nil && c.nested.level == 2 && c.dispatch != nil && cost == joinOverhead+2 {
		// An enclosing outer TLS alert record has no Interior frame
		// counterpart and is ordinary Entry traffic.
		return false, nil
	}
	if !input && c.nested != nil && c.nested.level == 2 && c.dispatch != nil && l != nil {
		if l.siblingOutput != 0 {
			return false, nil
		}
		if l.controlOutput != 0 && (cost == ardp.HeaderSize+joinOverhead ||
			cost == ardp.HeaderSize+5+joinOverhead || cost == ardp.HeaderSize+355+joinOverhead) {
			// Interior's own lane-zero EOF, ACCEPT and ADMIT records and the
			// JOIN lane's clean EOF remain ordinary enclosing traffic.
			return false, nil
		}
	}
	a := c.account(l)
	if input && c.nested != nil && c.nested.shared && c.nested.level == 1 {
		// Every shared Entry receipt terminates in exactly one accepted
		// Interior frame. Frames of the protected Stock sibling and other
		// ordinary children use ordinary accounting on both parents.
		// A lower-lane EOF is ordinary Session control even on a bound JOIN
		// lane: the JOIN stream never carries EOF as its own protocol frame.
		if kind == ardp.KindEOF {
			if err := c.nested.classifyOrdinary(kind, cost); err != nil {
				return false, err
			}
			return false, nil
		}
		join := a != nil
		if !join && l == nil {
			for _, bound := range []*nestedAccount{c.nested, c.second} {
				if bound != nil && bound.lane.id == id && bound.lane.finished && bound.lane.closed {
					a, l, join = bound, bound.lane, true
					break
				}
			}
		}
		if !join {
			retired := uint32(0)
			if d := c.nested.owner.entry.joins.dispatch; d != nil {
				retired = d.retiredID
			}
			if kind == ardp.KindEOF || id == 0 || retired == 0 || id != retired {
				if err := c.nested.classifyOrdinary(kind, cost); err != nil {
					return false, err
				}
				return false, nil
			}
			// A detached JOIN child keeps its late record for ordinary
			// classification under the surviving bound.
			return false, c.nested.classify(l, id, kind, cost)
		}
		// A late closed child can only spend free balance.
		if kind != ardp.KindBytes && kind != ardp.KindCredit && kind != ardp.KindClose && !(kind == ardp.KindForwardingCredit && c.opening != nil) {
			return false, errJoinFrame
		}
		if kind == ardp.KindForwardingCredit {
			if !l.s.solventNested() || cost != 20 || a.owner.opening == nil {
				return false, ErrJoinCapacity
			}
			if err := a.classify(l, id, kind, cost); err != nil {
				return false, err
			}
			c.setupSpent += cost
			c.live -= cost
			return true, nil
		}
	}
	if a == nil || kind != ardp.KindBytes && kind != ardp.KindCredit && kind != ardp.KindClose {
		return false, nil
	}
	if !input {
		c.pendingNestedOutput = nestedOutputPending{}
	}
	dir := 0
	if input {
		dir = 1
	}
	if !l.s.solventNested() {
		return false, ErrJoinCapacity
	}
	if m := c.dispatch; m != nil && !(m.single && kind == ardp.KindCredit) {
		if kind == ardp.KindCredit {
			if input {
				m.retireCredits(l.s)
			}
			if uint64(m.credits[dir].count+1)*nestedCreditWire > 2*nestedLocalReturns || !m.credits[dir].push(credit) {
				return false, ErrJoinCapacity
			}
			m.returns[dir] += cost
			c.live -= cost
			if !input {
				c.pendingNestedOutput = nestedOutputPending{valid: true, dispatch: m, owner: a.owner, retire: true}
			}
			return true, nil
		}
		if input {
			if err := c.acceptOuter(cost); err != nil {
				return true, err
			}
			if kind == ardp.KindBytes && cost > ardp.HeaderSize {
				if m.single && a != nil {
					// The one-side dispatch keeps the account's own CREDIT
					// envelope, so ordered payload retires it here.
					a.payload[1] += cost - ardp.HeaderSize
					a.retireNestedCredits(false)
				} else {
					m.payload[1] += cost - ardp.HeaderSize
					m.retireCredits(l.s)
				}
			}
			return true, nil
		}
		if l.paidOutput == nil {
			a = m.sending
			if a == nil || cost != 58 && cost != 55 || l.controlOutput == 0 {
				return false, errJoinFrame
			}
		}
	}
	if !input && kind == ardp.KindBytes && l.paidOutput != nil {
		p := l.paidOutput
		if p.lane != l || cost != min(p.left, uint64(joinPiece+a.level*joinOverhead)) {
			return false, errJoinFrame
		}
		return true, nil
	}
	if a.shared && a.level == 1 {
		if input {
			if err := a.classify(l, id, kind, cost); err != nil {
				return false, err
			}
		} else if kind == ardp.KindCredit || kind == ardp.KindClose {
			a.selectEnclosed()
		}
	}
	// An Interior CREDIT is 20 bytes, enclosed by a single 58-byte
	// frame at Entry. Even a final one-byte piece costs 77 there.
	if kind == ardp.KindClose || a.level == 2 && cost == 55 && (input || l.controlOutput != 0) {
		if cost != 17+uint64(a.level-1)*joinOverhead || a.terminal[dir] != 0 {
			return false, errJoinFrame
		}
		a.terminal[dir] = cost
	} else if kind == ardp.KindCredit || a.level == 2 && cost == nestedCreditWire+joinOverhead && (input || l.controlOutput != 0) {
		if input {
			a.retireNestedCredits(false)
		}
		budget := (joinMaximum()[a.level] - 2*joinPromise(joinWindow)[a.level] - joinControl) / 2
		if kind == ardp.KindCredit {
			own := budget
			if a.level == 2 {
				inner := (joinMaximum()[1] - 2*joinPromise(joinWindow)[1] - joinControl) / (2 * nestedCreditWire)
				own -= inner * (nestedCreditWire + joinOverhead)
			}
			if uint64(a.credits[dir].count+1)*nestedCreditWire > own || !a.credits[dir].push(credit) {
				return false, ErrJoinCapacity
			}
		} else {
			inner := (joinMaximum()[1] - 2*joinPromise(joinWindow)[1] - joinControl) / (2 * nestedCreditWire)
			envelope := inner * (nestedCreditWire + joinOverhead)
			if a.enc[dir]+cost > envelope {
				return false, ErrJoinCapacity
			}
			a.enc[dir] += cost
			a.enclosed[dir] += cost
		}
		a.control[dir] += cost
		if !input {
			pending := nestedOutputPending{valid: true, account: a, owner: a.owner, retire: true}
			if c.dispatch != nil && !c.dispatch.single {
				pending.dispatch = c.dispatch
			}
			c.pendingNestedOutput = pending
		}
	} else if a.level == 2 && cost == ardp.HeaderSize+joinOverhead && (input || l.controlOutput != 0) {
		// The enclosing Interior session ends a clean relay with its own
		// zero-body EOF frame. One TLS record carries it unchanged as a
		// 54-byte Entry BYTES frame; it is not part of the JOIN reservation.
		return false, nil
	} else if a.level == 2 && cost == joinOverhead+2 {
		// A TLS alert record carries two plaintext bytes (close_notify or a
		// fatal alert): 24 bytes of record plus the Entry header, framed as
		// one 40-byte BYTES record. The enclosing TLS reader classifies it.
		return false, nil
	} else if a.level == 2 && cost == ardp.HeaderSize+355+joinOverhead && !input && l.controlOutput != 0 {
		// The enclosing Interior parent replenishes itself with its own
		// lane-zero 371-byte ADMIT. Its Entry record is ordinary traffic of
		// that parent, never a JOIN frame enclosure.
		return false, nil
	} else if a.level == 2 && cost == ardp.HeaderSize+5+joinOverhead && (input || l.controlOutput != 0) {
		// The matching lane-zero 21-byte ACCEPT returns from the Interior
		// receiver inside one enclosing record and is likewise not JOIN data.
		return false, nil
	} else {
		overhead := uint64(a.level * joinOverhead)
		if !input || cost <= overhead || cost > joinPiece+overhead || cost > a.incoming {
			return false, errJoinFrame
		}
		if !a.lengths.push(cost) {
			return false, errJoinFrame
		}
		a.incoming -= cost
		a.data[1] += cost
	}
	if kind == ardp.KindBytes && cost > ardp.HeaderSize {
		amount := cost - ardp.HeaderSize
		if input {
			a.payload[1] += amount
			a.retireNestedCredits(false)
		} else {
			if !c.pendingNestedOutput.valid {
				c.pendingNestedOutput = nestedOutputPending{valid: true, account: a, dispatch: c.dispatch, owner: a.owner, retire: true}
			}
			c.pendingNestedOutput.account = a
			c.pendingNestedOutput.amount += amount
			if c.dispatch != nil {
				c.pendingNestedOutput.dispatch = c.dispatch
			}
		}
	}
	a.owner.held[a.level] -= cost
	c.live -= cost
	return true, nil
}

// retireNestedCredits reclaims credit slots only when ordered payload has
// fully consumed the granted bytes and both affected parents can restore
// their coverage from remaining free balance. No spent byte is refunded.
func (a *nestedAccount) retireNestedCredits(bothLocked bool) {
	for dir := range 2 {
		for a.credits[dir].count > 0 {
			grant := a.credits[dir].front()
			witness := a.payload[1-dir]
			if witness < a.credits[dir].floor || witness-a.credits[dir].floor < grant {
				break
			}
			if !a.restoreCreditCoverage(dir, bothLocked) {
				break
			}
			a.credits[dir].popFront()
		}
	}
}

// restoreCreditCoverage reserves one reused CREDIT slot from each affected
// parent's current free remainder. Caller holds this account's Session lock.
func (a *nestedAccount) restoreCreditCoverage(dir int, bothLocked bool) bool {
	r := a.owner
	if r.closed || r.retiring || r.released || r.ctx.Err() != nil || r.caller.Err() != nil || r.nested == nil {
		return false
	}
	s := a.lane.s
	if s.stopped || s.finishingRole || s.ctx.Err() != nil || a.lane.closed || a.lane.finished {
		return false
	}
	const own = uint64(nestedCreditWire)
	const enc = nestedCreditWire + joinOverhead
	if a.level == 1 {
		if !bothLocked {
			r.entry.mu.Lock()
			defer r.entry.mu.Unlock()
		}
		mirror := r.nested.accounts[1]
		if s.availableLocked() < own || r.entry.stopped || r.entry.finishingRole || r.entry.ctx.Err() != nil ||
			r.entry.availableLocked() < enc || mirror == nil || mirror.enc[dir] < enc {
			return false
		}
		r.held[1] += own
		s.joins.live += own
		r.held[2] += enc
		r.entry.joins.live += enc
		mirror.enc[dir] -= enc
		return true
	}
	if s.availableLocked() < own {
		return false
	}
	r.held[2] += own
	s.joins.live += own
	return true
}

func (a *nestedAccount) undoNestedCredit(dir int) {
	if a.credits[dir].count == 0 {
		return
	}
	a.credits[dir].popBack()
}

func (s *Session) solventNested() bool {
	return s.used <= s.limit && s.outputHeldLocked()+s.joins.live <= s.limit-s.used
}

func (c *joinCapacity) undoNestedControl(l *Lane, kind uint8, cost uint64) {
	if c.undoSetup(l, kind, cost) {
		return
	}
	if c.nestedLane(l) {
		a := c.account(l)
		if m := c.dispatch; m != nil {
			if cost == 20 && kind == ardp.KindCredit {
				m.undoCredit(0)
				m.returns[0] -= cost
				c.live += cost
				return
			}
			a = m.sending
		}
		if cost == 17 || cost == 55 {
			a.terminal[0] -= cost
		} else {
			a.control[0] -= cost
			if cost == nestedCreditWire && kind == ardp.KindCredit {
				a.undoNestedCredit(0)
			}
		}
		if cost == nestedCreditWire+joinOverhead && kind == ardp.KindBytes {
			a.enclosed[0] -= cost
			if a.enc[0] >= cost {
				a.enc[0] -= cost
			}
		}
		a.owner.held[a.level] += cost
		c.live += cost
	}
}

// Check the lengths from physical ingress, including the possibly
// one-byte final piece. No arithmetic projection substitutes for a receipt.
func (a *nestedAccount) match(size uint64) error {
	// In shared mode the Interior reader has already matched each
	// Entry frame to its authenticated Interior frame in wire order.
	if a.level == 2 && a.lane.s.joins.dispatch != nil {
		return nil
	}
	for size > 0 {
		n := min(size, joinPiece)
		if !a.lengths.take(n + uint64(a.level)*joinOverhead) {
			return errJoinFrame
		}
		size -= n
	}
	return nil
}
