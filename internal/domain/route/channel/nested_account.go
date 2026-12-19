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
	owner    *JoinReservation
	lane     *Lane
	level    int
	incoming uint64
	receipts []uint16
	// Actual debits excluding CREDIT. Direction 0 sends, 1 receives.
	data, control [2]uint64
	// Keep local and enclosed returns disjoint at Entry.
	enclosed [2]uint64
}

func (c *joinCapacity) nestedLane(l *Lane) bool {
	return c.nested != nil && c.nested.lane == l
}

// convertNested removes exactly the charge that the ordinary Session
// will debit. A selected payload already moved to paidOutputHeld, so
// its lower writer checks the actual amount without taking money twice.
func (c *joinCapacity) convertNested(l *Lane, kind uint8, cost uint64, input bool) (bool, error) {
	if !c.nestedLane(l) || kind != ardp.KindBytes && kind != ardp.KindCredit {
		return false, nil
	}
	a := c.nested
	dir := 0
	if input {
		dir = 1
	}
	if !l.s.solventNested() {
		return false, ErrJoinCapacity
	}
	if !input && kind == ardp.KindBytes && l.paidOutput != nil {
		p := l.paidOutput
		if p.lane != l || cost != min(p.left, uint64(joinPiece+a.level*joinOverhead)) {
			return false, errJoinFrame
		}
		return true, nil
	}
	// An Interior CREDIT is 20 bytes, enclosed by a single 58-byte
	// frame at Entry. Even a final one-byte piece costs 77 there.
	const credit = ardp.HeaderSize + 4
	if kind == ardp.KindCredit || a.level == 2 && cost == credit+joinOverhead && (input || l.controlOutput != 0) {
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
		if !input || cost <= overhead || cost > joinPiece+overhead || cost > a.incoming || len(a.receipts) == cap(a.receipts) {
			return false, errJoinFrame
		}
		a.receipts = append(a.receipts, uint16(cost))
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

func (c *joinCapacity) undoNestedControl(l *Lane, cost uint64) {
	if c.nestedLane(l) {
		a := c.nested
		a.control[0] -= cost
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
	for size > 0 {
		n := min(size, joinPiece)
		if len(a.receipts) == 0 || uint64(a.receipts[0]) != n+uint64(a.level*joinOverhead) {
			return errJoinFrame
		}
		a.receipts = a.receipts[1:]
		size -= n
	}
	return nil
}
