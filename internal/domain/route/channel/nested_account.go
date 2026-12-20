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

// One account under that parent's Session.mu. No call back up the
// nesting from a reader or writer holding the lower lock. The holder
// takes both locks in wire order to validate and settle a whole frame.
type nestedAccount struct {
	output   *paidFrameBudget
	owner    *JoinReservation
	lane     *Lane
	level    int
	incoming uint64
	shared   bool
	lengths  nestedLengths
	// Actual debits excluding CREDIT. Direction 0 sends, 1 receives.
	data, control, roleControl [2]uint64
	// Keep local and enclosed returns disjoint at Entry.
	enclosed, terminal [2]uint64
}

func (c *joinCapacity) nestedLane(l *Lane) bool {
	return c.account(l) != nil
}

// convertNested removes exactly the charge that the ordinary Session
// will debit. A selected payload already moved to paidOutputHeld, so
// its lower writer checks the actual amount without taking money twice.
func (c *joinCapacity) convertNested(l *Lane, id uint32, kind uint8, cost uint64, input bool) (bool, error) {
	if input && l == nil && c.opening != nil && c.nested == nil {
		return c.lateSetup(id, kind, cost)
	}
	if c.setupLane(l) {
		return c.consumeSetup(l, kind, cost, input)
	}
	a := c.account(l)
	if input && c.nested != nil && c.nested.shared && c.nested.level == 1 {
		// Every shared Entry receipt must terminate in exactly one accepted
		// Interior frame. A late closed child can only spend free balance.
		if kind != ardp.KindBytes && kind != ardp.KindCredit && kind != ardp.KindClose && !(kind == ardp.KindForwardingCredit && c.opening != nil) {
			return false, errJoinFrame
		}
		// Finish can remove a sealed lane before its reservation joins.
		// Use that exact account for settlement only. Session.read keeps
		// its nil lookup for the identifier floor and discards the body.
		if l == nil {
			for _, bound := range []*nestedAccount{c.nested, c.second} {
				if bound != nil && bound.lane.id == id && bound.lane.finished && bound.lane.closed {
					a, l = bound, bound.lane
					break
				}
			}
		}
		if a == nil {
			return false, c.nested.classify(l, id, kind, cost)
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
	dir := 0
	if input {
		dir = 1
	}
	if !l.s.solventNested() {
		return false, ErrJoinCapacity
	}
	if m := c.dispatch; m != nil {
		if kind == ardp.KindCredit {
			if m.returns[dir]+cost > 2*nestedLocalReturns {
				return false, ErrJoinCapacity
			}
			m.returns[dir] += cost
			c.live -= cost
			return true, nil
		}
		if input {
			return true, c.acceptOuter(cost)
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
	const credit = ardp.HeaderSize + 4
	if kind == ardp.KindClose || a.level == 2 && cost == 55 && (input || l.controlOutput != 0) {
		if cost != 17+uint64(a.level-1)*joinOverhead || a.terminal[dir] != 0 {
			return false, errJoinFrame
		}
		a.terminal[dir] = cost
	} else if kind == ardp.KindCredit || a.level == 2 && cost == credit+joinOverhead && (input || l.controlOutput != 0) {
		budget := (joinMaximum()[a.level] - 2*joinPromise(joinWindow)[a.level] - joinControl) / 2
		if a.level == 2 {
			inner := (joinMaximum()[1] - 2*joinPromise(joinWindow)[1] - joinControl) / (2 * credit)
			envelope := inner * (credit + joinOverhead)
			if kind == ardp.KindBytes {
				if a.enclosed[dir]+cost > envelope {
					return false, ErrJoinCapacity
				}
				a.enclosed[dir] += cost
			} else if a.control[dir]-a.enclosed[dir]+cost > budget-envelope {
				return false, ErrJoinCapacity
			}
		} else if a.control[dir]+cost > budget {
			return false, ErrJoinCapacity
		}
		a.control[dir] += cost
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
	a.owner.held[a.level] -= cost
	c.live -= cost
	return true, nil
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
			if cost == 20 {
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
		}
		if cost == ardp.HeaderSize+4+joinOverhead {
			a.enclosed[0] -= cost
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
