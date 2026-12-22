//go:build join_limits

package channel

import (
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// The setup allowance in U is shared by both directions. Its data
// bounds are per direction. A CREDIT has its own shared parent envelope.
const (
	setupCipher  = 8 << 10
	setupPieces  = 32
	setupControl = 4 << 10
	setupMaximum = 24 << 10
	setupReturns = 2 * 60
)

func (g *joinOpeningGroup) preparation(l *Lane) (*joinOpening, bool) {
	if g == nil || !g.frozen || l == nil {
		return nil, false
	}
	for _, r := range g.sides {
		if r == nil || r.nested != nil {
			continue
		}
		if l == r.child {
			return r.opening, true
		}
		if l == r.opening.lane {
			return r.opening, false
		}
	}
	return nil, false
}

func (c *joinCapacity) setupLane(l *Lane) bool {
	o, _ := c.opening.preparation(l)
	return o != nil
}

func (c *joinCapacity) ownsOutput(l *Lane, kind uint8) bool {
	if kind == ardp.KindClose && c.entryClose(l) {
		return false
	}
	return c.setupLane(l) || c.nestedLane(l) && (kind == ardp.KindBytes || kind == ardp.KindCredit || kind == ardp.KindClose)
}

// Interior's writer has the sole turn while TLS encloses this frame.
// Keep the association until its last lower write returns. A completed
// non-paid nested output publishes its causal payload witness only here.
func (c *joinCapacity) finishSetupOutput(l *Lane, success bool) {
	if p := c.pendingNestedOutput; p.valid {
		c.pendingNestedOutput = nestedOutputPending{}
		if success && p.owner != nil && p.owner.nested != nil && l.s != nil &&
			!p.owner.closed && !p.owner.retiring && !p.owner.released &&
			p.owner.ctx.Err() == nil && p.owner.caller.Err() == nil &&
			!l.s.stopped && !l.s.finishingRole && l.s.ctx.Err() == nil {
			if p.account != nil {
				if p.amount != 0 {
					p.account.payload[0] += p.amount
				}
				if p.retire {
					p.account.retireNestedCredits(false)
				}
			}
			if p.dispatch != nil {
				if p.amount != 0 {
					p.dispatch.payload[0] += p.amount
				}
				if p.retire {
					p.dispatch.retireCredits(l.s)
				}
			}
		}
	}
	o, outer := c.opening.preparation(l)
	if o == nil || outer {
		return
	}
	r := o.group.sides[o.index]
	r.entry.mu.Lock()
	r.entry.joins.selected -= o.group.sendingCost
	o.group.sending = nil
	o.group.sendingCost = 0
	r.entry.mu.Unlock()
}

func (c *joinCapacity) currentSetup(l *Lane, kind uint8) error {
	o, outer := c.opening.preparation(l)
	if o == nil {
		return nil
	}
	if outer {
		// The Interior admitted this exact record before entering the
		// shared TLS writer. A local stop cannot retract its ciphertext.
		// The original Entry writer still observes its own authority.
		return nil
	}
	r := o.group.sides[o.index]
	if kind != ardp.KindClose && (r.closed || r.ctx.Err() != nil || r.caller.Err() != nil || !time.Now().Before(o.target.Deadline)) {
		return net.ErrClosed
	}
	return nil
}

func (c *joinCapacity) consumeSetup(l *Lane, kind uint8, cost uint64, input bool) (bool, error) {
	o, outer := c.opening.preparation(l)
	if o == nil {
		return false, nil
	}
	s := l.s
	if !s.solventNested() || c.live < cost {
		return false, ErrJoinCapacity
	}
	g := o.group
	dir := 0
	if input {
		dir = 1
	}
	level := 0
	if outer {
		level = 1
	}
	if kind == ardp.KindCredit {
		if cost != 20 || g.returns[level][dir] >= setupReturns/2 {
			return false, ErrJoinCapacity
		}
	}
	var err error
	if outer {
		err = g.outerSetup(kind, cost, input)
	} else {
		r := g.sides[o.index]
		r.entry.mu.Lock()
		err = o.innerSetup(kind, cost, dir)
		r.entry.mu.Unlock()
	}
	if err != nil {
		return false, err
	}
	if kind == ardp.KindCredit {
		g.returns[level][dir]++
	}
	c.setupSpent += cost
	c.live -= cost
	return true, nil
}

func (g *joinOpeningGroup) setupRoom() uint64 {
	room := uint64(setupMaximum + setupReturns*58)
	if g.paired {
		room += setupMaximum
	}
	return room - g.chargedOuter - g.pending - g.sendingCost
}

func (g *joinOpeningGroup) outerSetup(kind uint8, cost uint64, input bool) error {
	if kind == ardp.KindCredit {
		return nil
	}
	if kind != ardp.KindBytes || cost < ardp.HeaderSize+joinOverhead || cost > setupCipher+ardp.HeaderSize+joinOverhead {
		return ErrJoinCapacity
	}
	if !input {
		o := g.sending
		if o == nil || cost != g.sendingCost || o.attributed+cost > setupMaximum+setupReturns*58 {
			return ErrJoinCapacity
		}
		// Transfer the selected enclosing work to this physical writer.
		// Its own selectedOutputCharge now counts it through actual debit.
		g.sides[o.index].entry.joins.selected -= cost
		g.sendingCost = 0
		o.attributed += cost
		g.chargedOuter += cost
		return nil
	}
	// Unclassified input can use the shared enclosed CREDIT allowance
	// only once across both sides. The Interior reader assigns it in order.
	if cost > g.setupRoom() || !g.outer.push(cost) {
		return ErrJoinCapacity
	}
	g.pending += cost
	return nil
}

// Called under Interior then Entry. Entry may read ahead of the TLS
// decoder; its original debit is matched in order, without a second charge.
func (o *joinOpening) innerSetup(kind uint8, cost uint64, dir int) error {
	enclosed := cost + joinOverhead
	d := &o.setup[dir]
	switch kind {
	case ardp.KindBytes:
		body := cost - ardp.HeaderSize
		if body > setupCipher-d.bytes || d.pieces >= setupPieces {
			return ErrJoinCapacity
		}
	case ardp.KindOpen, ardp.KindForwardingCredit, ardp.KindEOF, ardp.KindClose:
		available := uint64(setupControl) - o.control
		if !o.peerWindow && !(dir == 1 && kind == ardp.KindForwardingCredit) {
			// The peer can lend its funded window after its first child
			// joins. Keep this one enclosed announcement in the setup budget.
			available -= 58
		}
		if enclosed > available {
			return ErrJoinCapacity
		}
	case ardp.KindCredit:
	default:
		return ErrJoinCapacity
	}
	g := o.group
	if dir == 1 {
		if o.attributed+enclosed > setupMaximum+setupReturns*58 || g.pending < enclosed || !g.outer.take(enclosed) {
			return ErrJoinCapacity
		}
		o.attributed += enclosed
		g.chargedOuter += enclosed
		g.pending -= enclosed
		g.signalDrained()
	} else {
		if g.sending != nil || enclosed > g.setupRoom() || o.attributed+enclosed > setupMaximum+setupReturns*58 {
			return ErrJoinCapacity
		}
		g.sending = o
		g.sendingCost = enclosed
		g.sides[o.index].entry.joins.selected += enclosed
	}
	if kind == ardp.KindBytes {
		d.bytes += cost - ardp.HeaderSize
		d.pieces++
	} else if kind != ardp.KindCredit {
		o.control += enclosed
		if dir == 1 && kind == ardp.KindForwardingCredit {
			o.peerWindow = true
		}
	}
	return nil
}

func (c *joinCapacity) undoSetup(l *Lane, kind uint8, cost uint64) bool {
	o, outer := c.opening.preparation(l)
	if o == nil {
		return false
	}
	g := o.group
	level := 0
	if outer {
		level = 1
		if kind == ardp.KindBytes {
			g.sendingCost = cost
			l.s.joins.selected += cost
			g.sending.attributed -= cost
			g.chargedOuter -= cost
		}
	} else if kind == ardp.KindBytes {
		o.setup[0].bytes -= cost - ardp.HeaderSize
		o.setup[0].pieces--
	} else if kind != ardp.KindCredit {
		o.control -= cost + joinOverhead
	}
	if kind == ardp.KindCredit {
		g.returns[level][0]--
	}
	c.setupSpent -= cost
	c.live += cost
	return true
}

func (g *joinOpeningGroup) signalDrained() {
	if g.pending == 0 && g.drained != nil {
		close(g.drained)
		g.drained = nil
	}
}

// Finish may have removed the ID before the TLS reader decodes a record
// already debited on Entry. Reconcile it against its own original attempt,
// or against free money once that attempt has physically returned.
func (c *joinCapacity) lateSetup(id uint32, kind uint8, cost uint64) (bool, error) {
	g := c.opening
	if g == nil || c.nested != nil {
		return false, nil
	}
	for _, r := range g.sides {
		if r == nil {
			continue
		}
		if c != &r.interior.joins {
			return false, nil
		}
		l := r.opening.lane
		if l != nil && l.id == id && l.finished {
			return c.consumeSetup(l, kind, cost, true)
		}
	}
	if id == 0 || id != g.retiredID {
		return false, nil
	}
	for _, r := range g.sides {
		if r == nil {
			continue
		}
		e := r.entry
		e.mu.Lock()
		defer e.mu.Unlock()
		n := cost + joinOverhead
		if n > g.pending || n > e.availableLocked() || !g.outer.take(n) {
			return false, ErrJoinCapacity
		}
		e.joins.live += n
		e.joins.setupSpent -= n
		g.pending -= n
		g.signalDrained()
		break
	}
	return false, nil
}
